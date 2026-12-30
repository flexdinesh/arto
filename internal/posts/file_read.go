package posts

import (
	"context"
	"encoding/base64"
	"io"

	"github.com/flexdinesh/arto/internal/blob"
)

type FileRange struct {
	DataBase64 string `json:"data_base64"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
	TotalBytes int64  `json:"total_bytes"`
	Version    int    `json:"version"`
	EOF        bool   `json:"eof"`
	SHA256     string `json:"sha256"`
}

// ReadArtifactFile returns at most one chunk of one immutable version. It
// uses current actor-scoped access, including for a zero-byte read at EOF.
func (s *Service) ReadArtifactFile(ctx context.Context, a Actor, id string, version int, offset int64, limit int) (FileRange, error) {
	if offset < 0 {
		return FileRange{}, invalid("offset", "supply a nonnegative byte offset")
	}
	if limit < 1 || limit > FileChunkBytes {
		return FileRange{}, invalid("limit", "request between 1 and 262144 bytes")
	}
	ctx = blob.PrivateContext(ctx)
	d, key, err := s.resolveFile(ctx, a, id, version, false)
	if err != nil {
		return FileRange{}, uploadError(ctx, err)
	}
	if !d.Format.valid() {
		return FileRange{}, ErrNotFound
	}
	if offset > d.SizeBytes {
		return FileRange{}, invalid("offset", "request an offset within the declared file size")
	}
	_, reader, err := s.openResolvedFile(ctx, d, key)
	if err != nil {
		return FileRange{}, err
	}
	defer reader.Close()
	if _, err := reader.Seek(offset, io.SeekStart); err != nil {
		return FileRange{}, fileIOError(ctx, err)
	}
	n := min(int64(limit), d.SizeBytes-offset)
	data := make([]byte, n)
	if _, err := io.ReadFull(reader, data); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return FileRange{}, fileIOError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return FileRange{}, err
	}
	next := offset + n
	return FileRange{DataBase64: base64.StdEncoding.EncodeToString(data), Offset: offset,
		NextOffset: next, TotalBytes: d.SizeBytes, Version: version, EOF: next == d.SizeBytes, SHA256: d.SHA256}, nil
}
