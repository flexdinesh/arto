package posts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/store"
)

const (
	FormatTXT   Format = "txt"
	FormatLog   Format = "log"
	FormatCSV   Format = "csv"
	FormatJSON  Format = "json"
	FormatImage Format = "image"

	MaxTextFileBytes  = 25 * 1024 * 1024
	MaxImageFileBytes = 5 * 1024 * 1024
	filePutLifetime   = time.Hour
	filePutTimeout    = 10 * time.Minute
	fileOriginals     = "artifact-files/original/"
	fileIndexes       = "artifact-files/index/"
	filePreviews      = "artifact-files/preview/"
)

var (
	// ErrFileMissing means authorized metadata exists but its stored bytes do not.
	ErrFileMissing = errors.New("posts: artifact file is unavailable")
	// ErrFileStorage is a retryable storage failure, with no provider details.
	ErrFileStorage = errors.New("posts: artifact file storage failed")
)

func (f Format) isStoredFile() bool {
	switch f {
	case FormatTXT, FormatLog, FormatCSV, FormatJSON, FormatImage:
		return true
	default:
		return false
	}
}

// FileDescriptor holds verified, bounded facts about one immutable source.
// Name is the effective download basename on a read. None of these fields
// grants access to a blob.
type FileDescriptor struct {
	Format                     Format
	Name, MIME, SHA256         string
	SizeBytes                  int64
	ValidationVersion          int
	Lines, Rows, Width, Height int
	Checkpoints                []FileCheckpoint
	JSON                       *JSONIndex
	CSV                        *CSVIndex
	Image                      *ImageFacts
	LogCounts                  LogLevelCounts
	logBlocks                  map[int][]byte
}

// ValidatedFile passes the exact bytes and receipt from a format validator
// to persistence. Only internal Go callers may construct it. Persistence
// checks descriptor bounds and verifies size and digest before attachment.
// Source is consumed once and its lifetime belongs to the caller.
type ValidatedFile struct {
	FileDescriptor
	Source io.Reader
	image  *validatedImage
}

type pendingFile struct {
	FileDescriptor
	id, key   string
	extension string
	commit    *stagedCommit
	image     []pendingImageAsset
}

func (d FileDescriptor) extension() string {
	switch d.Format {
	case FormatTXT, FormatLog:
		if d.MIME == "text/plain" {
			return string(d.Format)
		}
	case FormatCSV:
		if d.MIME == "text/csv" {
			return "csv"
		}
	case FormatJSON:
		if d.MIME == "application/json" {
			return "json"
		}
	case FormatImage:
		switch d.MIME {
		case "image/png":
			return "png"
		case "image/jpeg":
			return "jpg"
		case "image/gif":
			return "gif"
		case "image/webp":
			return "webp"
		case "image/svg+xml":
			return "svg"
		}
	}
	return ""
}

func (f ValidatedFile) checkDescriptor() error {
	if err := validateStoredFilename(f.Name); err != nil {
		return err
	}
	if f.extension() == "" {
		return invalid("file", "use a verified media type for this format")
	}
	limit := fileSizeLimit(f.Format)
	if f.SizeBytes < 0 || f.SizeBytes > limit {
		return invalid("file", fmt.Sprintf("file size must be between 0 and %d bytes", limit))
	}
	digest, err := hex.DecodeString(f.SHA256)
	if err != nil || len(digest) != sha256.Size || strings.ToLower(f.SHA256) != f.SHA256 ||
		f.Source == nil || f.ValidationVersion < 1 ||
		f.Lines < 0 || f.Lines > MaxTextFileBytes || f.Rows < 0 || f.Rows > MaxTextFileBytes ||
		f.Width < 0 || f.Width > 16384 || f.Height < 0 || f.Height > 16384 || !f.validCheckpoints() || !f.validLogCounts() ||
		!f.validJSONIndex() || !f.validCSVIndex() || !f.validImageFacts() {
		return invalid("file", "supply a complete validation receipt for these exact bytes")
	}
	return verifyFileName(f.FileDescriptor)
}

func expectVersion(id string, current, expected int) error {
	if expected != 0 && current != expected {
		return fmt.Errorf("%w: post %s is at version %d, expected %d", ErrConflict, id, current, expected)
	}
	return nil
}

// CreateFile is the private persistence entry point for new formats. The
// legacy Create and CreateTx entry points continue to reject these formats.
func (s *Service) CreateFile(ctx context.Context, in CreateInput, file ValidatedFile) (Post, error) {
	return s.createFile(ctx, in, file, nil)
}

func (s *Service) createFile(ctx context.Context, in CreateInput, file ValidatedFile, commit *stagedCommit) (Post, error) {
	ctx = blob.PrivateContext(ctx)
	if err := requireActor(in.Actor); err != nil {
		return Post{}, err
	}
	if in.Format != file.Format || in.BodyMarkdown != "" || in.ArtifactHTML != "" || in.Filename != "" {
		return Post{}, invalid("file", "use the matching file format and supply source only through file")
	}
	if err := file.checkDescriptor(); err != nil {
		return Post{}, err
	}
	via, err := normalizeVia(in.Via)
	if err != nil {
		return Post{}, err
	}
	in.Via = via
	c := content{
		title: singleLine(in.Title), summary: in.Summary, alt: in.AltText, cover: in.CoverImageURL,
		canonical: in.CanonicalURL, status: in.Status, format: in.Format,
	}
	if c.status == "" {
		c.status = StatusPublished
	}
	if err := c.validateMetadata(); err != nil {
		return Post{}, err
	}
	if err := c.selectTitle(file.Name); err != nil {
		return Post{}, err
	}
	if in.Visibility != "" && !s.settable(in.Visibility) {
		return Post{}, s.invalidVisibility()
	}
	c.slug = slugify(in.Slug)
	if c.slug == "" {
		c.slug = deriveSlug(c.title, "")
	}
	if err := requireMember(ctx, s.db.Read, s.teams, in.Actor); err != nil {
		return Post{}, err
	}
	if _, err := activePersonaID(ctx, s.db.Read, in.Actor.UserID, "persona", normalizeHandle(in.Persona)); err != nil {
		return Post{}, err
	}
	c.file, err = s.putFile(ctx, file)
	if err != nil {
		return Post{}, err
	}
	c.file.commit = commit
	return s.create(ctx, in, c)
}

// UpdateFile edits metadata or replaces an existing file with a fresh copy of
// the same format. Every edit requires the current version, including
// metadata-only edits. Nil replacement keeps the existing descriptor.
func (s *Service) UpdateFile(ctx context.Context, in UpdateInput, replacement *ValidatedFile) (Post, error) {
	return s.updateFile(ctx, in, replacement, nil)
}

func (s *Service) updateFile(ctx context.Context, in UpdateInput, replacement *ValidatedFile, commit *stagedCommit) (Post, error) {
	ctx = blob.PrivateContext(ctx)
	if err := requireActor(in.Actor); err != nil {
		return Post{}, err
	}
	if err := validateFileUpdate(in); err != nil {
		return Post{}, err
	}
	var file *pendingFile
	if replacement != nil {
		cur, err := s.getPost(ctx, s.db.Read, in.Actor, in.ID)
		if err != nil {
			return Post{}, err
		}
		if !cur.Format.isStoredFile() {
			return Post{}, ErrNotFound
		}
		if err := expectVersion(cur.ID, cur.Version, in.ExpectedVersion); err != nil {
			return Post{}, err
		}
		if replacement.Format != cur.Format {
			return Post{}, invalid("format", "replace a file with the same format")
		}
		if in.AltText != nil {
			if _, err := normalizeAlt(cur.Format, *in.AltText); err != nil {
				return Post{}, err
			}
		}
		if err := replacement.checkDescriptor(); err != nil {
			return Post{}, err
		}
		file, err = s.putFile(ctx, *replacement)
		if err != nil {
			return Post{}, err
		}
		file.commit = commit
	}
	return s.update(ctx, in, true, file)
}

func validateFileUpdate(in UpdateInput) error {
	if in.ExpectedVersion < 1 {
		return invalid("expected_version", "supply the current artifact version")
	}
	if in.Format != nil || in.BodyMarkdown != nil || in.ArtifactHTML != nil {
		return invalid("file", "edit metadata or replace the file in its existing format")
	}
	return nil
}

func (s *Service) putFile(ctx context.Context, in ValidatedFile) (*pendingFile, error) {
	if s.blobs == nil {
		return nil, ErrFileStorage
	}
	if in.Format == FormatImage && !in.image.hasAssets() {
		return nil, invalid("file", "validate the image and generate its previews before saving")
	}
	key := fileOriginals + randomFileID()
	id := randomFileID()
	if err := s.reserveFilePut(ctx, key); err != nil {
		return nil, err
	}
	putCtx, cancel := context.WithTimeout(ctx, filePutTimeout)
	defer cancel()
	hash := sha256.New()
	if err := s.blobs.Put(putCtx, key, io.TeeReader(in.Source, hash), in.SizeBytes, blob.Meta{ContentType: in.MIME}); err != nil {
		if errors.Is(err, blob.ErrSizeMismatch) {
			return nil, invalid("file", "validated size does not match the source bytes")
		}
		return nil, fileIOError(ctx, err)
	}
	if hex.EncodeToString(hash.Sum(nil)) != in.SHA256 {
		return nil, invalid("file", "validated SHA-256 does not match the source bytes")
	}
	pending := &pendingFile{FileDescriptor: in.FileDescriptor, id: id, key: key, extension: in.extension()}
	if in.image != nil {
		var err error
		pending.image, err = s.putImageAssets(putCtx, in.image)
		if err != nil {
			return nil, err
		}
	}
	return pending, nil
}

func (s *Service) reserveFilePut(ctx context.Context, key string) error {
	_, err := s.db.Write.ExecContext(ctx, `INSERT INTO post_file_puts (storage_key, expires_at) VALUES ($1, $2)`,
		key, s.db.TimeArg(s.clock().Add(filePutLifetime)))
	return fileIOError(ctx, err)
}

func (s *Service) claimFilePut(ctx context.Context, tx *store.WriteTx, key string) error {
	var claimed string
	err := tx.QueryRowContext(ctx, `DELETE FROM post_file_puts WHERE storage_key = $1 AND expires_at > $2 RETURNING storage_key`,
		key, s.db.TimeArg(s.clock())).Scan(&claimed)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrFileStorage
	}
	if err != nil {
		return &fileDBError{err}
	}
	return nil
}

// attachFile is retry-safe. A failed attempt rolls the reservation back;
// a sweeper must never see a live key without a reservation or descriptor.
func (s *Service) attachFile(ctx context.Context, tx *store.WriteTx, postID, slug string, f *pendingFile) error {
	if err := s.claimFilePut(ctx, tx, f.key); err != nil {
		return err
	}
	name := f.Name
	if name == "" {
		name = slug + "." + f.extension
	}
	var jsonIndex *string
	if f.JSON != nil {
		data, err := json.Marshal(f.JSON)
		if err != nil {
			return ErrFileStorage
		}
		encoded := string(data)
		jsonIndex = &encoded
	}
	var csvStats *string
	var csvCheckpoints []byte
	if f.CSV != nil {
		data, err := json.Marshal(f.CSV.CSVStats)
		if err != nil {
			return ErrFileStorage
		}
		encoded := string(data)
		csvStats = &encoded
		csvCheckpoints = packCSVCheckpoints(f.CSV.checkpoints)
	}
	var logCounts *string
	if f.Format == FormatLog {
		counts, err := json.Marshal(f.LogCounts)
		if err != nil {
			return ErrFileStorage
		}
		encoded := string(counts)
		logCounts = &encoded
	}
	var frames, animated *int
	if f.Image != nil {
		frames = &f.Image.Frames
		n := 0
		if f.Image.Animated {
			n = 1
		}
		animated = &n
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO post_file_sources (id, post_id, format, storage_key, size_bytes, sha256, mime, name,
			validation_version, lines, data_rows, width, height, line_checkpoints, log_counts, json_index, csv_stats, csv_checkpoints,
			image_frames, image_animated)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)`,
		f.id, postID, string(f.Format), f.key, f.SizeBytes, f.SHA256, f.MIME, name,
		f.ValidationVersion, f.Lines, f.Rows, f.Width, f.Height, packCheckpoints(f.Checkpoints), logCounts, jsonIndex, csvStats, csvCheckpoints, frames, animated)
	if err != nil {
		return &fileDBError{err}
	}
	for block, levels := range f.logBlocks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO post_file_log_blocks (source_id, block, levels) VALUES ($1, $2, $3)`, f.id, block, levels); err != nil {
			return &fileDBError{err}
		}
	}
	return s.attachImageAssets(ctx, tx, f)
}

// Keep database error classification available to store.Tx without logging
// driver diagnostics that can contain the reservation or descriptor key.
type fileDBError struct{ cause error }

func (e *fileDBError) Error() string        { return ErrFileStorage.Error() }
func (e *fileDBError) Unwrap() error        { return e.cause }
func (e *fileDBError) Is(target error) bool { return target == ErrFileStorage }

// OpenFile opens the exact, current version readable by the actor. It
// rechecks membership, audience and version before opening storage. A stale
// version on a still-readable artifact returns ErrConflict.
func (s *Service) OpenFile(ctx context.Context, a Actor, id string, version int) (FileDescriptor, io.ReadSeekCloser, error) {
	return s.openFile(ctx, a, id, version, false)
}

// OpenFileRevision opens an exact historical version for its current author.
func (s *Service) OpenFileRevision(ctx context.Context, a Actor, id string, version int) (FileDescriptor, io.ReadSeekCloser, error) {
	return s.openFile(ctx, a, id, version, true)
}

// OpenReadableFile applies the same authorization as GetReadable followed by
// GetPublic. The exact descriptor and current version are resolved with that
// authorization in a single query. Agent reads use OpenFile instead.
func (s *Service) OpenReadableFile(ctx context.Context, userID, id string, version int) (FileDescriptor, io.ReadSeekCloser, error) {
	ctx = blob.PrivateContext(ctx)
	d, key, err := s.resolveReadableFile(ctx, userID, id, version)
	if err != nil {
		return FileDescriptor{}, nil, err
	}
	return s.openResolvedFile(ctx, d, key)
}

func (s *Service) resolveReadableFile(ctx context.Context, userID, id string, version int) (FileDescriptor, string, error) {
	var ar args
	where := []string{"p.id = " + ar.add(id), activeFormat("p")}
	var audience []string
	if userID != "" {
		audience = append(audience, "("+s.memberPost(ar.add(userID))+")")
	}
	if s.publicReads {
		audience = append(audience, "("+publicPost+")")
	}
	if len(audience) == 0 {
		return FileDescriptor{}, "", ErrNotFound
	}
	where = append(where, "("+strings.Join(audience, " OR ")+")")
	return s.selectFile(ctx, id, version, false, ` FROM posts p JOIN users au ON au.id = p.user_id`, "p", where, ar)
}

// DescribeReadableFile returns current reader-authorized facts without blob I/O.
func (s *Service) DescribeReadableFile(ctx context.Context, userID, id string, version int) (FileDescriptor, error) {
	d, _, err := s.resolveReadableFile(blob.PrivateContext(ctx), userID, id, version)
	return d, err
}

// DescribeFile resolves current or authored historical metadata without blob I/O.
func (s *Service) DescribeFile(ctx context.Context, a Actor, id string, version int, history bool) (FileDescriptor, error) {
	d, _, err := s.resolveFile(blob.PrivateContext(ctx), a, id, version, history)
	return d, err
}

func (s *Service) openFile(ctx context.Context, a Actor, id string, version int, history bool) (FileDescriptor, io.ReadSeekCloser, error) {
	ctx = blob.PrivateContext(ctx)
	d, key, err := s.resolveFile(ctx, a, id, version, history)
	if err != nil {
		return FileDescriptor{}, nil, err
	}
	return s.openResolvedFile(ctx, d, key)
}

func (s *Service) openResolvedFile(ctx context.Context, d FileDescriptor, key string) (FileDescriptor, io.ReadSeekCloser, error) {
	if s.blobs == nil {
		return FileDescriptor{}, nil, ErrFileStorage
	}
	reader, info, err := s.blobs.Open(ctx, key)
	if err != nil {
		return FileDescriptor{}, nil, fileIOError(ctx, err)
	}
	if info.Size != d.SizeBytes {
		_ = reader.Close()
		return FileDescriptor{}, nil, ErrFileStorage
	}
	return d, fileReader{ReadSeekCloser: reader, ctx: ctx, db: s.db.Read, key: key, lines: d.Lines, log: d.Format == FormatLog}, nil
}

func (s *Service) resolveFile(ctx context.Context, a Actor, id string, version int, history bool) (FileDescriptor, string, error) {
	if err := requireActor(a); err != nil {
		return FileDescriptor{}, "", err
	}
	if version < 1 {
		return FileDescriptor{}, "", invalid("version", "supply a positive artifact version")
	}
	var ar args
	where := []string{"p.id = " + ar.add(id)}
	join, scope := "p", ScopeTeam
	from := ` FROM posts p`
	if history {
		where = append(where, "r.version = "+ar.add(version))
		join, scope = "r", ScopeMine
		from += ` JOIN post_revisions r ON r.post_id = p.id`
	}
	where = append(where, scopeWhere(&ar, a, scope, s.teams, "p")...)
	return s.selectFile(ctx, id, version, history, from, join, where, ar)
}

func (s *Service) selectFile(ctx context.Context, id string, version int, history bool, from, join string, where []string, ar args) (FileDescriptor, string, error) {
	query := `SELECT p.version, f.format, f.name, f.mime, f.sha256, f.size_bytes, f.validation_version,
		f.lines, f.data_rows, f.width, f.height, f.storage_key, f.line_checkpoints, f.log_counts, f.json_index, f.csv_stats, f.csv_checkpoints,
		f.image_frames, f.image_animated` + from +
		` JOIN post_file_sources f ON f.post_id = p.id AND f.id = ` + join + `.file_source_id
		WHERE ` + strings.Join(where, " AND ")
	var d FileDescriptor
	var current int
	var key string
	var checkpoints, csvCheckpoints []byte
	var counts, jsonIndex, csvStats sql.NullString
	var frames, animated sql.NullInt64
	err := s.db.Read.QueryRowContext(ctx, query, ar...).Scan(&current, &d.Format, &d.Name, &d.MIME,
		&d.SHA256, &d.SizeBytes, &d.ValidationVersion, &d.Lines, &d.Rows, &d.Width, &d.Height, &key, &checkpoints, &counts, &jsonIndex, &csvStats, &csvCheckpoints, &frames, &animated)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return FileDescriptor{}, "", ErrNotFound
	case err != nil:
		return FileDescriptor{}, "", fileIOError(ctx, err)
	case version < 1:
		return FileDescriptor{}, "", invalid("version", "supply a positive artifact version")
	case !history && current != version:
		return FileDescriptor{}, "", expectVersion(id, current, version)
	case !artifactKey(key, fileOriginals):
		return FileDescriptor{}, "", ErrFileStorage
	}
	if counts.Valid && json.Unmarshal([]byte(counts.String), &d.LogCounts) != nil {
		return FileDescriptor{}, "", ErrFileStorage
	}
	if jsonIndex.Valid && json.Unmarshal([]byte(jsonIndex.String), &d.JSON) != nil {
		return FileDescriptor{}, "", ErrFileStorage
	}
	if csvStats.Valid {
		d.CSV = &CSVIndex{}
		if json.Unmarshal([]byte(csvStats.String), &d.CSV.CSVStats) != nil {
			return FileDescriptor{}, "", ErrFileStorage
		}
		d.CSV.checkpoints, err = unpackCSVCheckpoints(csvCheckpoints)
		if err != nil {
			return FileDescriptor{}, "", err
		}
	}
	d.Checkpoints, err = unpackCheckpoints(checkpoints)
	d.Image = imageFacts(frames, animated)
	if err != nil || !d.validCheckpoints() || !d.validLogCounts() || !d.validJSONIndex() || !d.validCSVIndex() || !d.validImageFacts() {
		return FileDescriptor{}, "", ErrFileStorage
	}
	return d, key, nil
}

// A lazy reader can fail after Open succeeds, including when a deletion
// races the first Read. Redact provider errors on every operation.
type fileReader struct {
	io.ReadSeekCloser
	ctx   context.Context
	db    querier
	key   string
	lines int
	log   bool
}

// LogLevelBlocks reads a bounded slice of the immutable level index selected
// by the authorized open. Missing blocks consist entirely of Unknown lines.
func (r fileReader) LogLevelBlocks(start, count int) ([]byte, error) {
	total := (r.lines + LogLevelBlockLines - 1) / LogLevelBlockLines
	if !r.log || count < 1 || count > LogLevelReadBlocks || start < 0 || start > total-count {
		return nil, ErrFileStorage
	}
	rows, err := r.db.QueryContext(r.ctx, `
		SELECT b.block, b.levels FROM post_file_log_blocks b
		JOIN post_file_sources f ON f.id = b.source_id
		WHERE f.storage_key = $1 AND b.block >= $2 AND b.block < $3`, r.key, start, start+count)
	if err != nil {
		return nil, fileIOError(r.ctx, err)
	}
	defer rows.Close()
	result := make([]byte, count*LogLevelBlockBytes)
	for rows.Next() {
		var block int
		var levels []byte
		if err := rows.Scan(&block, &levels); err != nil {
			return nil, fileIOError(r.ctx, err)
		}
		if len(levels) != LogLevelBlockBytes || block < start || block >= start+count {
			return nil, ErrFileStorage
		}
		copy(result[(block-start)*LogLevelBlockBytes:], levels)
	}
	return result, fileIOError(r.ctx, rows.Err())
}

func (r fileReader) Read(p []byte) (int, error) {
	n, err := r.ReadSeekCloser.Read(p)
	return n, fileIOError(r.ctx, err)
}

func (r fileReader) Seek(offset int64, whence int) (int64, error) {
	pos, err := r.ReadSeekCloser.Seek(offset, whence)
	return pos, fileIOError(r.ctx, err)
}

func (r fileReader) Close() error {
	return fileIOError(r.ctx, r.ReadSeekCloser.Close())
}

func fileIOError(ctx context.Context, err error) error {
	switch {
	case err == nil || err == io.EOF:
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, blob.ErrNotFound):
		return ErrFileMissing
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return context.Canceled
	default:
		return ErrFileStorage
	}
}
