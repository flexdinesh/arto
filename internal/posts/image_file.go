package posts

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/artifactimage"
	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/store"
)

const originalImageWarning = "The original is unchanged and may contain embedded location or device information."

// ImageFacts are immutable properties of the original. SVG animation has no
// fixed frame count. Dimensions and MIME live on the containing descriptor.
type ImageFacts struct {
	Frames   int  `json:"frames,omitempty"`
	Animated bool `json:"animated"`
}

func imageFacts(frames, animated sql.NullInt64) *ImageFacts {
	if !frames.Valid || !animated.Valid {
		return nil
	}
	return &ImageFacts{Frames: int(frames.Int64), Animated: animated.Int64 == 1}
}

func (d FileDescriptor) validImageFacts() bool {
	if d.Format != FormatImage {
		return d.Image == nil
	}
	if d.Image == nil || d.SizeBytes == 0 || d.Width < 1 || d.Height < 1 || d.extension() == "" {
		return false
	}
	switch d.MIME {
	case "image/svg+xml":
		return d.Image.Frames == 0
	case "image/gif":
		return d.Image.Frames >= 1 && d.Image.Frames <= 200 && d.Image.Animated == (d.Image.Frames > 1)
	default:
		return d.Image.Frames == 1 && !d.Image.Animated
	}
}

func normalizeAlt(format Format, value string) (string, error) {
	if format != FormatImage {
		if value != "" {
			return "", invalid("alt_text", "use alt text only for standalone images")
		}
		return "", nil
	}
	alt := singleLine(value)
	if !utf8.ValidString(alt) || strings.ContainsFunc(alt, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) {
		return "", invalid("alt_text", "use plain UTF-8 text without control characters")
	}
	if !strings.ContainsFunc(alt, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSymbol(r)
	}) {
		return "", invalid("alt_text", "describe the image in 1–300 characters")
	}
	if err := checkLen("alt_text", alt, 300); err != nil {
		return "", err
	}
	return alt, nil
}

type validatedImage struct {
	facts  ImageFacts
	assets artifactimage.Image
}

func (i *validatedImage) hasAssets() bool {
	return i != nil && len(i.assets.Preview.Data) > 0 && len(i.assets.Thumbnail.Data) > 0 &&
		len(i.assets.Detail.Data) > 0 && (len(i.assets.Animation.Data) > 0) == i.facts.Animated
}

// ValidateImage runs the same image checks as a write without generating assets.
func ValidateImage(ctx context.Context, source io.Reader) (FileFacts, error) {
	return validateImage(ctx, source, false)
}

func validateImage(ctx context.Context, source io.Reader, derive bool) (FileFacts, error) {
	data, err := io.ReadAll(io.LimitReader(source, MaxImageFileBytes+1))
	if err != nil {
		return FileFacts{}, err
	}
	if len(data) > MaxImageFileBytes {
		limit := int64(MaxImageFileBytes)
		return FileFacts{}, rejectFile("file_limit", "file", "reduce the original to at most 5242880 bytes", &limit)
	}
	parsed, err := artifactimage.Parse(ctx, data, derive)
	if err != nil {
		var rejected *artifactimage.Rejection
		if errors.As(err, &rejected) {
			return FileFacts{}, rejectFile(rejected.Code, "file", rejected.Fix, rejected.Offset)
		}
		return FileFacts{}, err
	}
	stats := FileStats{MIME: parsed.MIME, Width: &parsed.Width, Height: &parsed.Height, Animated: &parsed.Animated}
	if parsed.Frames != 0 {
		stats.Frames = &parsed.Frames
	}
	return FileFacts{
		MIME: parsed.MIME, ValidationVersion: 1, Stats: stats,
		image:    &validatedImage{facts: ImageFacts{Frames: parsed.Frames, Animated: parsed.Animated}, assets: parsed},
		Warnings: []FileFinding{{Code: "original_metadata", Field: "file", Fix: originalImageWarning}},
	}, nil
}

type pendingImageAsset struct {
	variant, key, mime string
	size               int64
}

func (s *Service) putImageAssets(ctx context.Context, image *validatedImage) ([]pendingImageAsset, error) {
	assets := []struct {
		variant string
		data    artifactimage.Asset
	}{
		{"preview", image.assets.Preview},
		{"thumbnail", image.assets.Thumbnail},
		{"detail", image.assets.Detail},
		{"animation", image.assets.Animation},
	}
	out := make([]pendingImageAsset, 0, len(assets))
	for _, asset := range assets {
		if len(asset.data.Data) == 0 {
			continue
		}
		next := pendingImageAsset{asset.variant, filePreviews + randomFileID(), asset.data.MIME, int64(len(asset.data.Data))}
		if err := s.reserveFilePut(ctx, next.key); err != nil {
			return nil, err
		}
		if err := s.blobs.Put(ctx, next.key, bytes.NewReader(asset.data.Data), next.size, blob.Meta{ContentType: next.mime}); err != nil {
			return nil, fileIOError(ctx, err)
		}
		out = append(out, next)
	}
	return out, nil
}

func (s *Service) attachImageAssets(ctx context.Context, tx *store.WriteTx, f *pendingFile) error {
	for _, asset := range f.image {
		if err := s.claimFilePut(ctx, tx, asset.key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO post_file_image_assets (source_id, variant, storage_key, mime, size_bytes)
			VALUES ($1, $2, $3, $4, $5)`, f.id, asset.variant, asset.key, asset.mime, asset.size); err != nil {
			return &fileDBError{err}
		}
	}
	return nil
}

// OpenReadableImage authorizes a generated asset against the exact current
// artifact version. The original has its own download path.
func (s *Service) OpenReadableImage(ctx context.Context, userID, id string, version int, variant string) (string, int64, io.ReadSeekCloser, error) {
	ctx = blob.PrivateContext(ctx)
	d, source, err := s.resolveReadableFile(ctx, userID, id, version)
	if err != nil {
		return "", 0, nil, err
	}
	return s.openImageAsset(ctx, d, source, variant)
}

// OpenImageRevision resolves the derivative through the current author's
// access to the exact historical version.
func (s *Service) OpenImageRevision(ctx context.Context, a Actor, id string, version int, variant string) (string, int64, io.ReadSeekCloser, error) {
	ctx = blob.PrivateContext(ctx)
	d, source, err := s.resolveFile(ctx, a, id, version, true)
	if err != nil {
		return "", 0, nil, err
	}
	return s.openImageAsset(ctx, d, source, variant)
}

func (s *Service) openImageAsset(ctx context.Context, d FileDescriptor, source, variant string) (string, int64, io.ReadSeekCloser, error) {
	if d.Format != FormatImage || variant == "animation" && !d.Image.Animated {
		return "", 0, nil, ErrNotFound
	}
	switch variant {
	case "preview", "thumbnail", "detail", "animation":
	default:
		return "", 0, nil, ErrNotFound
	}
	var asset pendingImageAsset
	err := s.db.Read.QueryRowContext(ctx, `SELECT a.storage_key, a.mime, a.size_bytes
		FROM post_file_image_assets a JOIN post_file_sources f ON f.id = a.source_id
		WHERE f.storage_key = $1 AND a.variant = $2`, source, variant).Scan(&asset.key, &asset.mime, &asset.size)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", 0, nil, ErrFileMissing
	case err != nil:
		return "", 0, nil, fileIOError(ctx, err)
	case s.blobs == nil || !artifactKey(asset.key, filePreviews):
		return "", 0, nil, ErrFileStorage
	}
	reader, info, err := s.blobs.Open(ctx, asset.key)
	if err != nil {
		return "", 0, nil, fileIOError(ctx, err)
	}
	if info.Size != asset.size || info.ContentType != asset.mime {
		_ = reader.Close()
		return "", 0, nil, ErrFileStorage
	}
	return asset.mime, asset.size, fileReader{ReadSeekCloser: reader, ctx: ctx}, nil
}
