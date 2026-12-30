// Package blob is arto's byte store for files kept outside the database
// (ADR 0025): an opaque key names one stored copy. A Store wraps a
// gocloud.dev/blob bucket on one of three drivers, opened by OpenFilesystem,
// OpenS3 or OpenMemory (chosen in internal/backends), and every driver passes
// the blobtest contract suite. Only this package imports gocloud.dev; it
// imports no other arto package.
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
	"time"

	gcblob "gocloud.dev/blob"
	"gocloud.dev/gcerrors"
)

var (
	// ErrNotFound reports that no blob is stored under the key.
	ErrNotFound = errors.New("blob: not found")
	// ErrInvalidKey reports a key or prefix that breaks the key rules.
	ErrInvalidKey = errors.New("blob: invalid key")
	// ErrSizeMismatch reports a Put whose reader did not yield exactly the
	// declared size.
	ErrSizeMismatch = errors.New("blob: size mismatch")
)

// MaxKeyLen bounds a key in bytes, so a key's last segment plus the
// filesystem driver's temp file or sidecar suffix fits one file name (255
// bytes).
const MaxKeyLen = 224

// reservedSuffixes end the names of the filesystem driver's own files: its
// metadata sidecars and its temp files ("<key>.<hex>.tmp"). No key segment
// may end in one, so List never mistakes them for blobs.
var reservedSuffixes = []string{".attrs", ".tmp"}

// contentTypeMeta is the metadata key holding Meta.ContentType. It is kept in
// metadata, not the driver's content type, so an empty content type stays
// empty instead of being sniffed or defaulted.
const contentTypeMeta = "arto-content-type"

// Meta is what a caller stores alongside the bytes.
type Meta struct {
	ContentType string
}

// Info describes a stored blob.
type Info struct {
	Size        int64
	ContentType string
	ModTime     time.Time
}

// Entry is one listed key with the time its blob was stored.
type Entry struct {
	Key     string
	ModTime time.Time
}

// Store keeps blobs by key in one bucket.
//
// Put reads exactly size bytes from r. A reader that yields fewer or more,
// a negative size or a cancelled context fails and stores nothing. A Put to
// an existing key replaces it atomically: readers see the old or the new
// bytes, never a partial blob, so repeating a Put is idempotent.
//
// Open and Stat return ErrNotFound for a missing key. Delete of a missing key
// succeeds. List yields every key starting with prefix (the empty prefix
// lists all) in no particular order; iteration stops at the first error.
// Every operation rejects a key or prefix that fails ValidKey or ValidPrefix
// with ErrInvalidKey.
type Store struct {
	bucket *gcblob.Bucket
	// name describes the bucket in errors (S3: bucket and endpoint).
	name string
	// beforeWrite runs before a Put writes any bytes (filesystem: makes the
	// file owner-only).
	beforeWrite func(as func(any) bool) error
}

// Put stores exactly size bytes from r under key.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, meta Meta) error {
	if err := ValidKey(key); err != nil {
		return err
	}
	if size < 0 {
		return fmt.Errorf("%w: negative size %d", ErrSizeMismatch, size)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Cancelling the writer's context before Close aborts the write on every
	// driver, so a failed copy never commits what it wrote so far.
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	opts := &gcblob.WriterOptions{ContentType: "application/octet-stream", BeforeWrite: s.beforeWrite}
	if meta.ContentType != "" {
		opts.ContentType = meta.ContentType
		opts.Metadata = map[string]string{contentTypeMeta: meta.ContentType}
	}
	w, err := s.bucket.NewWriter(wctx, key, opts)
	if err != nil {
		return s.mapErr(ctx, "put", key, err)
	}
	body := &exactReader{r: r, left: size}
	if _, err := io.Copy(w, body); err != nil {
		cancel()
		_ = w.Close()
		if errors.Is(body.err, ErrSizeMismatch) {
			return body.err
		}
		return s.mapErr(ctx, "put", key, err)
	}
	if err := w.Close(); err != nil {
		return s.mapErr(ctx, "put", key, err)
	}
	return nil
}

// Open returns a reader of the blob under key and its Info. The reader
// opens the bytes on its first Read and again after a Seek moves it, each
// time from the current offset to the end (S3: one ranged GET), so serving a
// range costs no more than reading from that offset. A key arto rewrites
// could serve the new bytes after a Seek; storage keys are never rewritten.
func (s *Store) Open(ctx context.Context, key string) (io.ReadSeekCloser, Info, error) {
	info, err := s.Stat(ctx, key)
	if err != nil {
		return nil, Info{}, err
	}
	return &reader{ctx: ctx, s: s, key: key, size: info.Size}, info, nil
}

// Stat returns the Info of the blob under key.
func (s *Store) Stat(ctx context.Context, key string) (Info, error) {
	if err := ValidKey(key); err != nil {
		return Info{}, err
	}
	a, err := s.bucket.Attributes(ctx, key)
	if err != nil {
		return Info{}, s.mapErr(ctx, "stat", key, err)
	}
	return Info{Size: a.Size, ContentType: a.Metadata[contentTypeMeta], ModTime: a.ModTime}, nil
}

// Delete removes the blob under key; a missing key succeeds.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ValidKey(key); err != nil {
		return err
	}
	if err := s.bucket.Delete(ctx, key); err != nil {
		if err := s.mapErr(ctx, "delete", key, err); !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

// List yields every key starting with prefix. Names in the bucket that are
// not valid keys (filesystem temp files and sidecars, foreign objects under
// an S3 prefix) were not stored by Put and are skipped.
func (s *Store) List(ctx context.Context, prefix string) iter.Seq2[Entry, error] {
	return func(yield func(Entry, error) bool) {
		if err := ValidPrefix(prefix); err != nil {
			yield(Entry{}, err)
			return
		}
		it := s.bucket.List(&gcblob.ListOptions{Prefix: prefix})
		for {
			obj, err := it.Next(ctx)
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				yield(Entry{}, s.mapErr(ctx, "list", prefix, err))
				return
			}
			if obj.IsDir || ValidKey(obj.Key) != nil {
				continue
			}
			if !yield(Entry{Key: obj.Key, ModTime: obj.ModTime}, nil) {
				return
			}
		}
	}
}

// Check lists at most one key, proving the bucket is reachable: for S3, that
// the endpoint, credentials, bucket and list permission work.
func (s *Store) Check(ctx context.Context) error {
	if _, _, err := s.bucket.ListPage(ctx, gcblob.FirstPageToken, 1, nil); err != nil {
		return fmt.Errorf("blob: %s: %w", s.name, err)
	}
	return nil
}

// Close releases the bucket.
func (s *Store) Close() error {
	return s.bucket.Close()
}

// mapErr turns a gocloud error into ErrNotFound, the caller's context error
// or an error naming the operation and key.
func (s *Store) mapErr(ctx context.Context, op, key string, err error) error {
	if gcerrors.Code(err) == gcerrors.NotFound {
		return fmt.Errorf("%w: %q", ErrNotFound, key)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("blob: %s %q in %s: %w", op, key, s.name, err)
}

// reader is Open's io.ReadSeekCloser. It reports EOF at the end itself, so
// it never asks a driver for the empty range there (S3 answers 416).
type reader struct {
	ctx  context.Context
	s    *Store
	key  string
	size int64
	pos  int64
	// r reads from rpos; nil until the first Read and after a Seek moves pos.
	r    *gcblob.Reader
	rpos int64
}

func (r *reader) Read(p []byte) (int, error) {
	if r.pos >= r.size {
		return 0, io.EOF
	}
	if r.r != nil && r.rpos != r.pos {
		_ = r.r.Close()
		r.r = nil
	}
	if r.r == nil {
		rr, err := r.s.bucket.NewRangeReader(r.ctx, r.key, r.pos, -1, nil)
		if err != nil {
			return 0, r.s.mapErr(r.ctx, "read", r.key, err)
		}
		r.r, r.rpos = rr, r.pos
	}
	n, err := r.r.Read(p)
	r.pos += int64(n)
	r.rpos = r.pos
	switch {
	case err == nil:
		return n, nil
	case errors.Is(err, io.EOF):
		if r.pos < r.size {
			return n, io.ErrUnexpectedEOF
		}
		return n, io.EOF
	default:
		return n, r.s.mapErr(r.ctx, "read", r.key, err)
	}
}

func (r *reader) Seek(offset int64, whence int) (int64, error) {
	var pos int64
	switch whence {
	case io.SeekStart:
		pos = offset
	case io.SeekCurrent:
		pos = r.pos + offset
	case io.SeekEnd:
		pos = r.size + offset
	default:
		return r.pos, fmt.Errorf("blob: seek: invalid whence %d", whence)
	}
	if pos < 0 {
		return r.pos, fmt.Errorf("blob: seek: negative position %d", pos)
	}
	r.pos = pos
	return pos, nil
}

func (r *reader) Close() error {
	if r.r == nil {
		return nil
	}
	err := r.r.Close()
	r.r = nil
	return err
}

// exactReader yields exactly left bytes of r. Before handing over the last
// byte it checks that r has nothing more, so a long reader fails the write
// before it completes; a short one fails at its early EOF.
type exactReader struct {
	r    io.Reader
	left int64
	err  error
}

func (e *exactReader) Read(p []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}
	if e.left == 0 {
		if e.err = e.atEnd(); e.err == nil {
			e.err = io.EOF
		}
		return 0, e.err
	}
	if int64(len(p)) > e.left {
		p = p[:e.left]
	}
	n, err := e.r.Read(p)
	e.left -= int64(n)
	if e.left == 0 {
		if e.err = e.atEnd(); e.err != nil {
			return 0, e.err
		}
		e.err = io.EOF
		return n, nil
	}
	if errors.Is(err, io.EOF) {
		e.err = fmt.Errorf("%w: reader ended %d bytes short of the declared size", ErrSizeMismatch, e.left)
		return n, e.err
	}
	return n, err
}

// atEnd reports an error unless r is at EOF.
func (e *exactReader) atEnd() error {
	var extra [1]byte
	switch m, err := io.ReadFull(e.r, extra[:]); {
	case m > 0:
		return fmt.Errorf("%w: reader yields more than the declared size", ErrSizeMismatch)
	case errors.Is(err, io.EOF):
		return nil
	default:
		return err
	}
}

// ValidKey reports whether key may name a blob: 1 to MaxKeyLen bytes of
// lowercase ASCII letters, digits, '.', '_', '-' in segments separated by '/'.
// It rejects absolute keys, empty segments, segments starting with '.' (so
// "." and ".." never traverse) and segments ending in ".attrs" or ".tmp"
// (the filesystem driver's own files). Lowercase only, so two keys never
// collide on a case-insensitive filesystem.
func ValidKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w: empty", ErrInvalidKey)
	}
	if len(key) > MaxKeyLen {
		return fmt.Errorf("%w: longer than %d bytes", ErrInvalidKey, MaxKeyLen)
	}
	for seg := range strings.SplitSeq(key, "/") {
		if err := validSegment(seg); err != nil {
			return fmt.Errorf("%w: %q: %w", ErrInvalidKey, key, err)
		}
	}
	return nil
}

// ValidPrefix reports whether prefix may select keys for List: empty, or the
// start of a valid key, optionally ending in '/'.
func ValidPrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if err := ValidKey(strings.TrimSuffix(prefix, "/")); err != nil {
		return fmt.Errorf("prefix: %w", err)
	}
	return nil
}

func validSegment(seg string) error {
	if seg == "" {
		return errors.New("empty segment")
	}
	if seg[0] == '.' {
		return errors.New("segment starts with '.'")
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '.' || c == '_' || c == '-') {
			return fmt.Errorf("character %q not allowed (use a-z, 0-9, '.', '_', '-')", c)
		}
	}
	for _, suffix := range reservedSuffixes {
		if strings.HasSuffix(seg, suffix) {
			return fmt.Errorf("segment ends in reserved %q", suffix)
		}
	}
	return nil
}
