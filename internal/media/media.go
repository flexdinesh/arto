// Package media stores uploaded images and serves them. Image bytes live in
// a blob.Store under an opaque storage key, random per stored copy and never
// reused (ADR 0025); the database keeps metadata, ownership and the key.
// Images are deduplicated by content and managed by the users who uploaded
// them in a team: every operation takes the acting Owner (team and user),
// checks in SQL that the user is an enabled member of the team, and any
// other row is ErrNotFound. The exceptions are OpenPublic (anyone with an image's URL may
// fetch it, so link posts can show their images), InstanceStats (counts
// only) and the storage maintenance (blob deletes, orphan sweep), which never
// return content.
//
// Bytes are put before the transaction that records them; a blob is deleted
// by a job enqueued in the transaction that removes its row, and a periodic
// sweep removes blobs no row references once they are older than a grace
// period (an upload that never committed).
package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // register decoder
	_ "image/jpeg" // register decoder
	_ "image/png"  // register decoder
	"io"
	"strings"
	"time"
	"unicode/utf8"

	_ "golang.org/x/image/webp" // register decoder

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/svgimage"
)

const (
	// DefaultMaxBytes is the upload limit when Options.MaxBytes is zero.
	DefaultMaxBytes = 5 << 20
	// MaxAltRunes is advertised to agents by mcpserver's upload_image.
	MaxAltRunes  = 300
	maxDimension = 16384
	idLen        = 24
	defaultLimit = 50
	maxLimit     = 200
	// KeyPrefix starts every image storage key; the orphan sweep lists only
	// keys under it.
	KeyPrefix = "media/"
	// DefaultOrphanGrace is how old an unreferenced blob must be before the
	// sweep deletes it when Options.OrphanGrace is zero: far longer than any
	// upload transaction.
	DefaultOrphanGrace = 24 * time.Hour
)

var ErrNotFound = errors.New("media: not found")

// ValidationError reports an invalid input: Field is user, team, data or alt. Use
// errors.As to detect it.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// Owner is the user acting in one team, the media library's key (ADR
// 0042). It mirrors posts.Actor (media may not import posts) with the same
// rule: both fields are required and the user must be an enabled member of
// the team.
type Owner struct{ TeamID, UserID string }

// requireOwner rejects an owner without a user or a team.
func requireOwner(o Owner) error {
	if o.UserID == "" {
		return invalid("user", "required")
	}
	if o.TeamID == "" {
		return invalid("team", "required")
	}
	return nil
}

// memberOf is true when $2 (the user) is an enabled member of $1 (the team).
const memberOf = `EXISTS (SELECT 1 FROM team_members tm JOIN users mu ON mu.id = tm.user_id AND mu.disabled_at IS NULL
	WHERE tm.team_id = $1 AND tm.user_id = $2)`

// requireMember returns ErrNotFound unless o's user is an enabled member of
// o's team.
func requireMember(ctx context.Context, q querier, o Owner) error {
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT `+memberOf, o.TeamID, o.UserID).Scan(&ok); err != nil {
		return fmt.Errorf("media: check membership: %w", err)
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// Image is stored image metadata as seen by one owner: Alt and CreatedAt are
// that owner's (identical bytes uploaded by several users share one blob).
type Image struct {
	ID          string
	ContentType string
	Ext         string
	Alt         string
	Filename    string // the uploaded file's basename; "" when the client sent none
	Width       int
	Height      int
	Size        int64
	CreatedAt   time.Time
}

// Path is the public URL path of the image.
func (i Image) Path() string { return "/media/" + i.ID + "." + i.Ext }

// Options configures a Service. Blobs and Jobs are required.
type Options struct {
	MaxBytes int64
	Now      func() time.Time
	// Blobs stores image bytes.
	Blobs *blob.Store
	// Jobs queues blob deletes; RegisterCleanup adds their workers to it.
	Jobs *jobs.Queue
	// RetainBlobs, when it reports true, makes blob deletes and the orphan
	// sweep keep every blob (store.DB.HasUpgradeSnapshots: a restored
	// snapshot may name them again). The sweep removes them once it reports
	// false. Nil never retains.
	RetainBlobs func() (bool, error)
	// OrphanGrace defaults to DefaultOrphanGrace.
	OrphanGrace time.Duration
}

// Service stores and retrieves images. It is safe for concurrent use.
type Service struct {
	db       *store.DB
	blobs    *blob.Store
	jobs     *jobs.Queue
	retain   func() (bool, error)
	grace    time.Duration
	maxBytes int64
	now      func() time.Time
}

// NewService returns the media service. It panics without Blobs or Jobs:
// that is a wiring bug.
func NewService(db *store.DB, opts Options) *Service {
	if opts.Blobs == nil || opts.Jobs == nil {
		panic("media: Options.Blobs and Options.Jobs are required")
	}
	s := &Service{
		db: db, blobs: opts.Blobs, jobs: opts.Jobs, retain: opts.RetainBlobs,
		grace: opts.OrphanGrace, maxBytes: opts.MaxBytes, now: opts.Now,
	}
	if s.maxBytes <= 0 {
		s.maxBytes = DefaultMaxBytes
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.grace <= 0 {
		s.grace = DefaultOrphanGrace
	}
	return s
}

// MaxBytes is the largest image Upload accepts.
func (s *Service) MaxBytes() int64 { return s.maxBytes }

// UploadInput is raw image bytes plus alt text. Filename is optional: only
// its basename is kept, and an unsafe one is dropped.
type UploadInput struct {
	Data     []byte
	Alt      string
	Filename string
}

type format struct {
	contentType, ext, decoder string
}

// sniff identifies supported formats by magic bytes.
func sniff(b []byte) (format, bool) {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return format{"image/png", "png", "png"}, true
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return format{"image/jpeg", "jpg", "jpeg"}, true
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return format{"image/gif", "gif", "gif"}, true
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return format{"image/webp", "webp", "webp"}, true
	}
	return format{}, false
}

var extTypes = map[string]string{"png": "image/png", "jpg": "image/jpeg", "gif": "image/gif", "webp": "image/webp", "svg": "image/svg+xml"}

// Upload validates and stores an image for o. Identical bytes share one
// stored blob across owners. already reports whether o already had the
// image; then the existing image (with its original alt text) is returned,
// taking the file name if it had none.
// A user who is not an enabled member of the team gets ErrNotFound.
func (s *Service) Upload(ctx context.Context, o Owner, in UploadInput) (img Image, already bool, err error) {
	if err := requireOwner(o); err != nil {
		return Image{}, false, err
	}
	alt := strings.Join(strings.Fields(in.Alt), " ")
	if alt == "" {
		return Image{}, false, invalid("alt", "required")
	}
	if utf8.RuneCountInString(alt) > MaxAltRunes {
		return Image{}, false, invalid("alt", "must be at most %d characters", MaxAltRunes)
	}
	if len(in.Data) == 0 {
		return Image{}, false, invalid("data", "empty")
	}
	if int64(len(in.Data)) > s.maxBytes {
		return Image{}, false, invalid("data", "%d bytes exceeds the limit of %d bytes", len(in.Data), s.maxBytes)
	}
	f, ok := sniff(in.Data)
	var cfg image.Config
	if !ok && bytes.HasPrefix(bytes.TrimSpace(in.Data), []byte("<")) {
		parsed, parseErr := svgimage.Parse(in.Data)
		if parseErr != nil {
			return Image{}, false, invalid("data", "%s", parseErr)
		}
		in.Data = parsed.Animated
		if int64(len(in.Data)) > s.maxBytes {
			return Image{}, false, invalid("data", "normalized SVG exceeds the limit of %d bytes", s.maxBytes)
		}
		f = format{contentType: "image/svg+xml", ext: "svg"}
		cfg.Width, cfg.Height = parsed.Width, parsed.Height
	} else if !ok {
		return Image{}, false, invalid("data", "unsupported type (allowed: png, jpeg, gif, webp, svg)")
	} else {
		var name string
		cfg, name, err = image.DecodeConfig(bytes.NewReader(in.Data))
		if err != nil || name != f.decoder {
			return Image{}, false, invalid("data", "cannot decode %s", f.ext)
		}
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxDimension || cfg.Height > maxDimension {
		return Image{}, false, invalid("data", "dimensions %dx%d out of range (max %d px per side)", cfg.Width, cfg.Height, maxDimension)
	}

	filename := cleanFilename(in.Filename)
	sum := sha256.Sum256(in.Data)
	id := hex.EncodeToString(sum[:])[:idLen]
	now := s.db.TimeArg(s.now().UTC().Truncate(time.Microsecond))

	// A non-member stores nothing; the transaction checks again.
	if err := requireMember(ctx, s.db.Read, o); err != nil {
		return Image{}, false, err
	}
	// Identical bytes already stored need no new copy. Otherwise the copy is
	// put before the transaction; if it never commits, the sweep removes it.
	var key string
	var exists int
	switch err := s.db.Read.QueryRowContext(ctx, `SELECT 1 FROM images WHERE id = $1`, id).Scan(&exists); {
	case errors.Is(err, sql.ErrNoRows):
		if key, err = s.put(ctx, in.Data, f.contentType); err != nil {
			return Image{}, false, err
		}
	case err != nil:
		return Image{}, false, fmt.Errorf("media: check stored: %w", err)
	}
	for {
		err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
			if err := requireMember(ctx, tx, o); err != nil {
				return err
			}
			if key == "" {
				// The existing row may have lost its last owner since.
				if err := tx.QueryRowContext(ctx, `SELECT 1 FROM images WHERE id = $1`, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
					return errImageGone
				} else if err != nil {
					return fmt.Errorf("media: check stored: %w", err)
				}
			} else {
				res, err := tx.ExecContext(ctx, `
					INSERT INTO images (id, content_type, ext, width, height, size, storage_key, created_at)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (id) DO NOTHING`,
					id, f.contentType, f.ext, cfg.Width, cfg.Height, len(in.Data), key, now)
				if err != nil {
					return fmt.Errorf("media: insert: %w", err)
				}
				if n, err := res.RowsAffected(); err != nil {
					return fmt.Errorf("media: insert: %w", err)
				} else if n == 0 {
					// A concurrent upload stored the same bytes first: this
					// copy stays unused.
					if err := s.enqueueDelete(ctx, tx, key); err != nil {
						return err
					}
				}
			}
			res, err := tx.ExecContext(ctx, `
				INSERT INTO image_owners (image_id, team_id, user_id, alt, filename, created_at)
				VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (image_id, team_id, user_id) DO NOTHING`,
				id, o.TeamID, o.UserID, alt, filename, now)
			if err != nil {
				return fmt.Errorf("media: insert owner: %w", err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("media: insert owner: %w", err)
			}
			already = n == 0
			if already && filename != "" {
				if _, err := tx.ExecContext(ctx, `
					UPDATE image_owners SET filename = $1
					WHERE image_id = $2 AND team_id = $3 AND user_id = $4 AND filename = ''`,
					filename, id, o.TeamID, o.UserID); err != nil {
					return fmt.Errorf("media: name image: %w", err)
				}
			}
			img, err = getImage(ctx, tx, o, id)
			return err
		})
		if !errors.Is(err, errImageGone) {
			break
		}
		if key, err = s.put(ctx, in.Data, f.contentType); err != nil {
			return Image{}, false, err
		}
	}
	if err != nil {
		return Image{}, false, err
	}
	return img, already, nil
}

// errImageGone reports, inside Upload's transaction, that the stored image
// it meant to share was deleted after the check.
var errImageGone = errors.New("media: stored image deleted concurrently")

// newKey returns a fresh random storage key.
func newKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand)
	return KeyPrefix + hex.EncodeToString(b[:])
}

// put stores data under a new key and returns the key.
func (s *Service) put(ctx context.Context, data []byte, contentType string) (string, error) {
	key := newKey()
	if err := s.blobs.Put(ctx, key, bytes.NewReader(data), int64(len(data)), blob.Meta{ContentType: contentType}); err != nil {
		return "", fmt.Errorf("media: store bytes: %w", err)
	}
	return key, nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type scanner interface{ Scan(dest ...any) error }

// ownedFrom joins images to one owner's rows while the user is an enabled
// member of the team: the team is always $1 and the user $2.
const (
	imageCols = `i.id, i.content_type, i.ext, o.alt, o.filename, i.width, i.height, i.size, o.created_at`
	ownedFrom = ` FROM images i JOIN image_owners o ON o.image_id = i.id AND o.team_id = $1 AND o.user_id = $2 AND ` + memberOf
)

func scanImage(s scanner, extra ...any) (Image, error) {
	var img Image
	dest := append([]any{&img.ID, &img.ContentType, &img.Ext, &img.Alt, &img.Filename, &img.Width, &img.Height, &img.Size, store.ScanTime(&img.CreatedAt)}, extra...)
	if err := s.Scan(dest...); err != nil {
		return Image{}, err
	}
	return img, nil
}

func getImage(ctx context.Context, q querier, o Owner, id string) (Image, error) {
	img, err := scanImage(q.QueryRowContext(ctx, `SELECT `+imageCols+ownedFrom+` WHERE i.id = $3`, o.TeamID, o.UserID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Image{}, ErrNotFound
	}
	if err != nil {
		return Image{}, fmt.Errorf("media: get: %w", err)
	}
	return img, nil
}

// Get returns metadata of an image o owns.
func (s *Service) Get(ctx context.Context, o Owner, id string) (Image, error) {
	if err := requireOwner(o); err != nil {
		return Image{}, err
	}
	return getImage(ctx, s.db.Read, o, id)
}

// Entry is an image with its place in its owner's library, newest first.
type Entry struct {
	Image
	Position int    // from 1
	Total    int    // images in the library
	Newer    string // the previous entry's id; "" for the first
	Older    string // the next entry's id; "" for the last
}

// Entry returns an image o owns with its neighbours in List's order.
func (s *Service) Entry(ctx context.Context, o Owner, id string) (Entry, error) {
	if err := requireOwner(o); err != nil {
		return Entry{}, err
	}
	var e Entry
	var err error
	e.Image, err = scanImage(s.db.Read.QueryRowContext(ctx, `
		WITH library AS (
			SELECT image_id, row_number() OVER newest AS position, count(*) OVER () AS total,
				COALESCE(lag(image_id) OVER newest, '') AS newer, COALESCE(lead(image_id) OVER newest, '') AS older
			FROM image_owners WHERE team_id = $1 AND user_id = $2
			WINDOW newest AS (ORDER BY created_at DESC, image_id DESC))
		SELECT `+imageCols+`, l.position, l.total, l.newer, l.older`+ownedFrom+`
		JOIN library l ON l.image_id = i.id WHERE i.id = $3`, o.TeamID, o.UserID, id),
		&e.Position, &e.Total, &e.Newer, &e.Older)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, fmt.Errorf("media: entry: %w", err)
	}
	return e, nil
}

// Open returns metadata and bytes of an image o owns. The caller closes the
// content.
func (s *Service) Open(ctx context.Context, o Owner, id string) (Image, io.ReadSeekCloser, error) {
	if err := requireOwner(o); err != nil {
		return Image{}, nil, err
	}
	var key string
	img, err := scanImage(s.db.Read.QueryRowContext(ctx,
		`SELECT `+imageCols+`, i.storage_key`+ownedFrom+` WHERE i.id = $3`, o.TeamID, o.UserID, id), &key)
	if errors.Is(err, sql.ErrNoRows) {
		return Image{}, nil, ErrNotFound
	}
	if err != nil {
		return Image{}, nil, fmt.Errorf("media: open: %w", err)
	}
	c, err := s.content(ctx, id, key)
	return img, c, err
}

// OpenPublic returns metadata and bytes of any owned image, for serving by
// URL to anyone. Alt is empty (it is per owner); an image no one owns is
// ErrNotFound. The caller closes the content.
func (s *Service) OpenPublic(ctx context.Context, id string) (Image, io.ReadSeekCloser, error) {
	var (
		img Image
		key string
	)
	err := s.db.Read.QueryRowContext(ctx, `
		SELECT i.id, i.content_type, i.ext, i.width, i.height, i.size, i.created_at, i.storage_key FROM images i
		WHERE i.id = $1 AND EXISTS (SELECT 1 FROM image_owners o WHERE o.image_id = i.id)`, id).
		Scan(&img.ID, &img.ContentType, &img.Ext, &img.Width, &img.Height, &img.Size, store.ScanTime(&img.CreatedAt), &key)
	if errors.Is(err, sql.ErrNoRows) {
		return Image{}, nil, ErrNotFound
	}
	if err != nil {
		return Image{}, nil, fmt.Errorf("media: open public: %w", err)
	}
	c, err := s.content(ctx, id, key)
	return img, c, err
}

// content opens the blob named by key, the stored copy of image id.
func (s *Service) content(ctx context.Context, id, key string) (io.ReadSeekCloser, error) {
	rc, _, err := s.blobs.Open(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("media: open bytes of %s: %w", id, err)
	}
	return rc, nil
}

// List returns o's images, most recently added first, and their total
// count. limit <= 0 means 50; it is capped at 200.
func (s *Service) List(ctx context.Context, o Owner, offset, limit int) ([]Image, int, error) {
	if err := requireOwner(o); err != nil {
		return nil, 0, err
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	var total int
	if err := s.db.Read.QueryRowContext(ctx,
		`SELECT count(*) FROM image_owners WHERE team_id = $1 AND user_id = $2 AND `+memberOf, o.TeamID, o.UserID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("media: count: %w", err)
	}
	rows, err := s.db.Read.QueryContext(ctx, `SELECT `+imageCols+ownedFrom+`
		ORDER BY o.created_at DESC, o.image_id DESC LIMIT $3 OFFSET $4`, o.TeamID, o.UserID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("media: list: %w", err)
	}
	defer rows.Close()
	var out []Image
	for rows.Next() {
		img, err := scanImage(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("media: scan: %w", err)
		}
		out = append(out, img)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("media: rows: %w", err)
	}
	return out, total, nil
}

// Delete removes o's ownership of an image, and the stored image once no
// owner remains; its blob is deleted by a job after the commit. Posts
// referencing it are not modified.
func (s *Service) Delete(ctx context.Context, o Owner, id string) error {
	if err := requireOwner(o); err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *store.WriteTx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM image_owners WHERE team_id = $1 AND user_id = $2 AND image_id = $3 AND `+memberOf,
			o.TeamID, o.UserID, id)
		if err != nil {
			return fmt.Errorf("media: delete: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("media: delete: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		var key string
		err = tx.QueryRowContext(ctx, `DELETE FROM images WHERE id = $1
			AND NOT EXISTS (SELECT 1 FROM image_owners WHERE image_id = $1) RETURNING storage_key`, id).Scan(&key)
		switch {
		case errors.Is(err, sql.ErrNoRows): // another owner keeps it
			return nil
		case err != nil:
			return fmt.Errorf("media: delete stored image: %w", err)
		}
		return s.enqueueDelete(ctx, tx, key)
	})
}

// InstanceStats are image counts across every owner.
type InstanceStats struct {
	Images int   // stored images with at least one owner
	Bytes  int64 // their total size, each stored blob counted once
}

// InstanceStats returns aggregate counts over all owned images. It is one of
// the few ops not scoped to an owner and returns counts only, never images.
func (s *Service) InstanceStats(ctx context.Context) (InstanceStats, error) {
	var st InstanceStats
	err := s.db.Read.QueryRowContext(ctx, `
		SELECT count(*), coalesce(sum(i.size), 0) FROM images i
		WHERE EXISTS (SELECT 1 FROM image_owners o WHERE o.image_id = i.id)`).Scan(&st.Images, &st.Bytes)
	if err != nil {
		return InstanceStats{}, fmt.Errorf("media: instance stats: %w", err)
	}
	return st, nil
}
