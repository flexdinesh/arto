package posts

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/store"
)

const (
	FileChunkBytes = 256 * 1024
	uploadLifetime = time.Hour
	uploadQuota    = 4
	stagingPrefix  = "artifact-files/staging/"
)

var (
	ErrUploadExpired  = errors.New("upload expired: begin a new upload")
	ErrUploadConsumed = errors.New("upload already used: begin a new upload for a different write")
	ErrUploadAborted  = errors.New("upload aborted: begin a new upload")
	ErrUploadQuota    = errors.New("four incomplete uploads are active: finish or abort one before beginning another")
)

// UploadProgress is safe to return to an agent. Expiry is absolute.
type UploadProgress struct {
	ID         string    `json:"upload_id"`
	ExpiresAt  time.Time `json:"expires_at"`
	ChunkBytes int       `json:"chunk_size_bytes"`
	NextOffset int64     `json:"next_offset"`
}

// UploadOffsetError tells the caller where to resume, including on check/save.
type UploadOffsetError struct {
	NextOffset int64 `json:"next_offset"`
}

func (e *UploadOffsetError) Error() string {
	return fmt.Sprintf("upload offset mismatch: resume at byte %d", e.NextOffset)
}

type stagedUpload struct {
	UploadProgress
	format                       Format
	size                         int64
	digest, requestHash, receipt string
	aborted                      int
}

type stagedPart struct {
	offset, size int64
	digest, key  string
}

func randomFileID() string {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	return hex.EncodeToString(nonce[:])
}

func digestBytes(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func fileSizeLimit(format Format) int64 {
	if format == FormatImage {
		return MaxImageFileBytes
	}
	return MaxTextFileBytes
}

// BeginArtifactUpload allocates only temporary metadata. Serializable
// inserts and the quota predicate also cover concurrent begins on replicas.
func (s *Service) BeginArtifactUpload(ctx context.Context, a Actor, format Format, size int64, digest string) (UploadProgress, error) {
	ctx = blob.PrivateContext(ctx)
	if err := requireActor(a); err != nil {
		return UploadProgress{}, err
	}
	if !format.isStoredFile() {
		return UploadProgress{}, invalid("format", "supply a file artifact format")
	}
	minimum := int64(1)
	if format == FormatTXT || format == FormatLog {
		minimum = 0
	}
	if limit := fileSizeLimit(format); size < minimum || size > limit {
		return UploadProgress{}, invalid("size_bytes", fmt.Sprintf("declare between %d and %d bytes for this format", minimum, limit))
	}
	if digest != "" && (len(digest) != 64 || !validHex(digest)) {
		return UploadProgress{}, invalid("sha256", "supply a 64-character hexadecimal SHA-256 digest")
	}
	if s.blobs == nil {
		return UploadProgress{}, ErrFileStorage
	}
	id := randomFileID()
	var progress UploadProgress
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		if err := requireMember(ctx, tx, s.teams, a); err != nil {
			return err
		}
		now := s.clock()
		progress = UploadProgress{ID: id, ExpiresAt: now.Add(uploadLifetime).UTC().Truncate(time.Microsecond), ChunkBytes: FileChunkBytes}
		var inserted string
		err := tx.QueryRowContext(ctx, `
			INSERT INTO artifact_uploads (id, user_id, team_id, format, size_bytes, sha256, expires_at)
			SELECT $1, $2, $3, $4, $5, $6, $7
			WHERE $5 = 0 OR (SELECT count(*) FROM artifact_uploads
				WHERE user_id = $2 AND team_id = $3 AND next_offset < size_bytes AND aborted = 0
					AND expires_at > $8) < $9
			RETURNING id`,
			id, a.UserID, a.TeamID, string(format), size, strings.ToLower(digest),
			s.db.TimeArg(progress.ExpiresAt), s.db.TimeArg(now), uploadQuota).Scan(&inserted)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUploadQuota
		}
		return err
	})
	if err != nil {
		return UploadProgress{}, uploadError(ctx, err)
	}
	return progress, nil
}

func validHex(value string) bool {
	_, err := hex.DecodeString(value)
	return err == nil
}

func (s *Service) scopedUpload(ctx context.Context, q querier, a Actor, id string) (stagedUpload, error) {
	if err := requireActor(a); err != nil {
		return stagedUpload{}, err
	}
	if len(id) != 32 || !validHex(id) {
		return stagedUpload{}, ErrNotFound
	}
	query := `SELECT format, size_bytes, sha256, next_offset, expires_at, aborted, request_sha256, receipt
		FROM artifact_uploads u WHERE u.id = $1 AND u.user_id = $2 AND u.team_id = $3 AND ` + memberOf("u.team_id", "$2")
	if !s.teams {
		query += " AND u.team_id = " + installationTeam
	}
	u := stagedUpload{UploadProgress: UploadProgress{ID: id, ChunkBytes: FileChunkBytes}}
	err := q.QueryRowContext(ctx, query, id, a.UserID, a.TeamID).Scan(&u.format, &u.size, &u.digest,
		&u.NextOffset, store.ScanTime(&u.ExpiresAt), &u.aborted, &u.requestHash, &u.receipt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return stagedUpload{}, ErrNotFound
	case err != nil:
		return stagedUpload{}, err
	case !u.ExpiresAt.After(s.clock()):
		return stagedUpload{}, ErrUploadExpired
	}
	return u, nil
}

func (u stagedUpload) available() error {
	if u.aborted != 0 {
		return ErrUploadAborted
	}
	if u.receipt != "" {
		return ErrUploadConsumed
	}
	return nil
}

// decodeFileBase64 rejects a decoded overrun before allocating its buffer.
// One canonical spelling represents each part. Data URIs are excluded.
func decodeFileBase64(data, field string) ([]byte, error) {
	if len(data) > base64.StdEncoding.EncodedLen(FileChunkBytes) {
		return nil, invalid(field, "supply at most 262144 decoded bytes")
	}
	if len(data)%4 != 0 || strings.ContainsAny(data, "\r\n") {
		return nil, invalid(field, "supply standard padded base64 on one line")
	}
	n := base64.StdEncoding.DecodedLen(len(data))
	if strings.HasSuffix(data, "=") {
		n--
		if strings.HasSuffix(data, "==") {
			n--
		}
	}
	if n > FileChunkBytes {
		return nil, invalid(field, "supply at most 262144 decoded bytes")
	}
	decoded := make([]byte, n)
	if _, err := base64.StdEncoding.Strict().Decode(decoded, []byte(data)); err != nil {
		return nil, invalid(field, "supply standard padded base64 on one line")
	}
	return decoded, nil
}

// PutArtifactChunk accepts one sequential part or an exact retry of a
// confirmed part. Blob I/O runs once, outside the retryable transaction.
func (s *Service) PutArtifactChunk(ctx context.Context, a Actor, id string, offset int64, encoded string) (UploadProgress, error) {
	ctx = blob.PrivateContext(ctx)
	u, err := s.scopedUpload(ctx, s.db.Read, a, id)
	if err != nil {
		return UploadProgress{}, uploadError(ctx, err)
	}
	if err := u.available(); err != nil {
		return UploadProgress{}, err
	}
	if offset < 0 || offset%FileChunkBytes != 0 {
		return UploadProgress{}, invalid("offset", "supply a nonnegative offset aligned to the upload chunk size")
	}
	data, err := decodeFileBase64(encoded, "data_base64")
	if err != nil {
		return UploadProgress{}, err
	}
	part := stagedPart{offset: offset, size: int64(len(data)), digest: digestBytes(data)}
	same, err := checkUploadPart(ctx, s.db.Read, u, part)
	if err != nil || same {
		return u.UploadProgress, uploadError(ctx, err)
	}
	if s.blobs == nil {
		return UploadProgress{}, ErrFileStorage
	}
	part.key = stagingPrefix + randomFileID()
	putCtx, cancel := context.WithTimeout(ctx, filePutTimeout)
	defer cancel()
	if err := s.blobs.Put(putCtx, part.key, bytes.NewReader(data), part.size, blob.Meta{}); err != nil {
		return UploadProgress{}, uploadError(ctx, err)
	}
	var progress UploadProgress
	err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
		u, err := s.scopedUpload(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if err := u.available(); err != nil {
			return err
		}
		same, err = checkUploadPart(ctx, tx, u, part)
		if err != nil {
			return err
		}
		progress = u.UploadProgress
		if same {
			return nil
		}
		progress.NextOffset += part.size
		if _, err := tx.ExecContext(ctx, `UPDATE artifact_uploads SET next_offset = $1 WHERE id = $2`, progress.NextOffset, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO artifact_upload_parts (upload_id, byte_offset, size_bytes, sha256, storage_key)
			VALUES ($1, $2, $3, $4, $5)`, id, offset, part.size, part.digest, part.key)
		return err
	})
	if err != nil {
		// The result of a failed commit can be ambiguous. The sweep can
		// safely reclaim this key after checking durable references.
		return UploadProgress{}, uploadError(ctx, err)
	}
	if same {
		_ = s.blobs.Delete(putCtx, part.key)
	}
	return progress, nil
}

func checkUploadPart(ctx context.Context, q querier, u stagedUpload, part stagedPart) (bool, error) {
	if part.offset > u.NextOffset {
		return false, &UploadOffsetError{NextOffset: u.NextOffset}
	}
	need := min(int64(FileChunkBytes), u.size-part.offset)
	if need <= 0 {
		return false, invalid("offset", "the upload is complete; retry a confirmed part or finalize the upload")
	}
	if part.size != need {
		return false, invalid("data_base64", fmt.Sprintf("supply exactly %d bytes at this offset", need))
	}
	if part.offset == u.NextOffset {
		return false, nil
	}
	var digest string
	err := q.QueryRowContext(ctx, `SELECT sha256 FROM artifact_upload_parts WHERE upload_id = $1 AND byte_offset = $2`,
		u.ID, part.offset).Scan(&digest)
	if err != nil {
		return false, err
	}
	if digest != part.digest {
		return false, &UploadOffsetError{NextOffset: u.NextOffset}
	}
	return true, nil
}

// AbortArtifactUpload is idempotent while the aborted ID remains scoped and
// unexpired. Abort and consumption serialize on the upload row.
func (s *Service) AbortArtifactUpload(ctx context.Context, a Actor, id string) error {
	ctx = blob.PrivateContext(ctx)
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		u, err := s.scopedUpload(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if u.receipt != "" {
			return ErrUploadConsumed
		}
		if u.aborted != 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE artifact_uploads SET aborted = 1 WHERE id = $1`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM artifact_upload_parts WHERE upload_id = $1`, id)
		return err
	})
	return uploadError(ctx, err)
}

func uploadError(ctx context.Context, err error) error {
	var offset *UploadOffsetError
	var validation *ValidationError
	switch {
	case err == nil, errors.Is(err, ErrNotFound), errors.Is(err, ErrUploadQuota),
		errors.Is(err, ErrUploadExpired), errors.Is(err, ErrUploadConsumed), errors.Is(err, ErrUploadAborted),
		errors.Is(err, ErrConflict), errors.As(err, &offset), errors.As(err, &validation):
		return err
	default:
		return fileIOError(ctx, err)
	}
}
