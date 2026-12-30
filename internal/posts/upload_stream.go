package posts

import (
	"bytes"
	"context"
	"io"
)

// snapshotParts gets at most 100 immutable references. The upload's
// confirmed offset was read from scoped SQL before this query. Only a
// complete upload can reach here, so that list cannot grow.
func (s *Service) snapshotParts(ctx context.Context, a Actor, u stagedUpload) ([]stagedPart, error) {
	query := `SELECT p.byte_offset, p.size_bytes, p.sha256, p.storage_key
		FROM artifact_upload_parts p JOIN artifact_uploads u ON u.id = p.upload_id
		WHERE u.id = $1 AND u.user_id = $2 AND u.team_id = $3 AND u.aborted = 0 AND u.receipt = ''
			AND u.expires_at > $4 AND ` + memberOf("u.team_id", "$2")
	if !s.teams {
		query += " AND u.team_id = " + installationTeam
	}
	rows, err := s.db.Read.QueryContext(ctx, query+" ORDER BY p.byte_offset LIMIT 101",
		u.ID, a.UserID, a.TeamID, s.db.TimeArg(s.clock()))
	if err != nil {
		return nil, fileIOError(ctx, err)
	}
	defer rows.Close()
	var parts []stagedPart
	var offset int64
	for rows.Next() {
		var p stagedPart
		if err := rows.Scan(&p.offset, &p.size, &p.digest, &p.key); err != nil {
			return nil, fileIOError(ctx, err)
		}
		if p.offset != offset || p.size != min(int64(FileChunkBytes), u.size-offset) ||
			p.size <= 0 || !artifactKey(p.key, stagingPrefix) {
			return nil, ErrFileStorage
		}
		parts = append(parts, p)
		offset += p.size
	}
	if err := rows.Err(); err != nil {
		return nil, fileIOError(ctx, err)
	}
	if offset != u.size {
		// If authorization or lifecycle changed, preserve that outcome.
		fresh, err := s.scopedUpload(ctx, s.db.Read, a, u.ID)
		if err != nil {
			return nil, uploadError(ctx, err)
		}
		if err := fresh.available(); err != nil {
			return nil, err
		}
		return nil, ErrFileStorage
	}
	return parts, nil
}

// stagedReader buffers a single part, verifies it, and closes the blob
// before handing bytes to the validator or the permanent blob writer.
type stagedReader struct {
	ctx     context.Context
	s       *Service
	parts   []stagedPart
	buffer  []byte
	current bytes.Reader
}

func (r *stagedReader) Read(out []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(out) == 0 {
		return 0, nil
	}
	if r.current.Len() == 0 {
		if len(r.parts) == 0 {
			return 0, io.EOF
		}
		p := r.parts[0]
		if r.buffer == nil {
			r.buffer = make([]byte, FileChunkBytes)
		}
		data := r.buffer[:p.size]
		if r.s.blobs == nil {
			return 0, ErrFileStorage
		}
		body, info, err := r.s.blobs.Open(r.ctx, p.key)
		if err != nil {
			return 0, stagedReadError(r.ctx)
		}
		if info.Size != p.size {
			_ = body.Close()
			return 0, ErrFileStorage
		}
		_, err = io.ReadFull(body, data)
		closeErr := body.Close()
		if err != nil || closeErr != nil || digestBytes(data) != p.digest {
			return 0, stagedReadError(r.ctx)
		}
		r.current.Reset(data)
		r.parts = r.parts[1:]
	}
	return r.current.Read(out)
}

func stagedReadError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return ErrFileStorage
}
