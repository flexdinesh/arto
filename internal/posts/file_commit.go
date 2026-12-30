package posts

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/store"
)

const uploadReceiptLifetime = 15 * time.Minute

// FileCommit is the compact, source-free outcome of a committed file write.
// A staged replay returns the original ID and version, even after later edits.
type FileCommit struct {
	ID         string          `json:"id"`
	Version    int             `json:"version"`
	Validation *FileValidation `json:"validation,omitempty"`
	Metadata   *Metadata       `json:"metadata,omitempty"`
}

type stagedCommit struct {
	id, requestHash string
	result          FileCommit
}

func newStagedCommit(src FileSource, operation string, in any) *stagedCommit {
	if src.UploadID == nil {
		return nil
	}
	// These inputs contain only scalars and pointers to scalars. Include
	// operation, name and any departure from the default CSV header mode.
	var hasHeader *bool
	if src.HasHeader != nil && !*src.HasHeader {
		hasHeader = src.HasHeader
	}
	data, _ := json.Marshal(struct {
		Operation string
		Name      string
		Input     any
		HasHeader *bool `json:",omitempty"`
	}{operation, src.Name, in, hasHeader})
	return &stagedCommit{id: *src.UploadID, requestHash: digestBytes(data)}
}

func (c *stagedCommit) replay(ctx context.Context, s *Service, q querier, a Actor) (bool, error) {
	if c == nil {
		return false, nil
	}
	u, err := s.scopedUpload(ctx, q, a, c.id)
	if err != nil {
		return false, err
	}
	if u.receipt == "" {
		return false, u.available()
	}
	if u.requestHash != c.requestHash {
		return false, ErrUploadConsumed
	}
	if err := json.Unmarshal([]byte(u.receipt), &c.result); err != nil {
		return false, ErrFileStorage
	}
	return true, nil
}

// CreateArtifactFile revalidates before writing an original. A staged
// source is consumed atomically with the post, revision and first publish.
func (s *Service) CreateArtifactFile(ctx context.Context, in CreateInput, src FileSource, validate FileValidator) (FileCommit, error) {
	ctx = blob.PrivateContext(ctx)
	if in.BodyMarkdown != "" || in.ArtifactHTML != "" || in.Filename != "" {
		return FileCommit{}, invalid("file", "supply file without body_markdown, artifact_html or filename")
	}
	if err := src.check(in.Format); err != nil {
		return FileCommit{}, err
	}
	if _, err := normalizeAlt(in.Format, in.AltText); err != nil {
		return FileCommit{}, err
	}
	intent := in
	intent.Via = ""
	commit := newStagedCommit(src, "create", intent)
	if replay, err := commit.replay(ctx, s, s.db.Read, in.Actor); replay || err != nil {
		return commit.result, uploadError(ctx, err)
	}
	file, receipt, err := s.validateFile(ctx, in.Actor, in.Format, src, validate, true)
	if err != nil {
		return s.fileCommitResult(ctx, in.Actor, Post{}, receipt, commit, err)
	}
	if commit != nil {
		commit.result.Validation = &receipt
	}
	p, err := s.createFile(ctx, in, file, commit)
	return s.fileCommitResult(ctx, in.Actor, p, receipt, commit, err)
}

// UpdateArtifactFile preserves the descriptor for metadata-only edits. A
// replacement reads and validates the source in the existing format.
func (s *Service) UpdateArtifactFile(ctx context.Context, in UpdateInput, format Format, src *FileSource, validate FileValidator) (FileCommit, error) {
	ctx = blob.PrivateContext(ctx)
	if err := requireActor(in.Actor); err != nil {
		return FileCommit{}, err
	}
	if err := validateFileUpdate(in); err != nil {
		return FileCommit{}, err
	}
	if src != nil {
		if err := src.check(format); err != nil {
			return FileCommit{}, err
		}
	}
	var commit *stagedCommit
	if src != nil {
		intent := in
		intent.Via = ""
		commit = newStagedCommit(*src, "update", struct {
			Format Format
			UpdateInput
		}{format, intent})
		if replay, err := commit.replay(ctx, s, s.db.Read, in.Actor); replay || err != nil {
			return commit.result, uploadError(ctx, err)
		}
	}
	cur, err := s.getPost(ctx, s.db.Read, in.Actor, in.ID)
	if err != nil {
		return s.fileCommitResult(ctx, in.Actor, Post{}, FileValidation{}, commit, err)
	}
	if !cur.Format.isStoredFile() || cur.Format != format {
		return FileCommit{}, ErrNotFound
	}
	if err := expectVersion(cur.ID, cur.Version, in.ExpectedVersion); err != nil {
		return s.fileCommitResult(ctx, in.Actor, Post{}, FileValidation{}, commit, err)
	}
	if in.AltText != nil {
		if _, err := normalizeAlt(format, *in.AltText); err != nil {
			return FileCommit{}, err
		}
	}
	if src == nil {
		p, err := s.updateFile(ctx, in, nil, nil)
		return s.fileCommitResult(ctx, in.Actor, p, FileValidation{}, nil, err)
	}
	file, receipt, err := s.validateFile(ctx, in.Actor, format, *src, validate, true)
	if err != nil {
		return s.fileCommitResult(ctx, in.Actor, Post{}, receipt, commit, err)
	}
	if commit != nil {
		commit.result.Validation = &receipt
	}
	p, err := s.updateFile(ctx, in, &file, commit)
	return s.fileCommitResult(ctx, in.Actor, p, receipt, commit, err)
}

func (s *Service) fileCommitResult(ctx context.Context, a Actor, p Post, receipt FileValidation, commit *stagedCommit, err error) (FileCommit, error) {
	if err != nil {
		// A concurrent finalization may have won after our first lookup,
		// including before the optimistic version check.
		if replay, replayErr := commit.replay(ctx, s, s.db.Read, a); replay {
			return commit.result, nil
		} else if replayErr != nil {
			err = replayErr
		}
		var rejected *FileRejection
		if errors.As(err, &rejected) {
			return FileCommit{}, err
		}
		return FileCommit{}, uploadError(ctx, err)
	}
	if commit != nil {
		return commit.result, nil
	}
	out := committedFile(a, p, nil)
	if receipt.Valid {
		out.Validation = &receipt
	}
	return out, nil
}

func committedFile(a Actor, p Post, validation *FileValidation) FileCommit {
	metadata := p.Metadata(a.UserID, string(p.Visibility))
	return FileCommit{ID: p.ID, Version: p.Version, Validation: validation, Metadata: &metadata}
}

func (s *Service) fileWriteTx(ctx context.Context, a Actor, f *pendingFile, out *Post, write func(*store.WriteTx) error) error {
	if f == nil || f.commit == nil {
		return s.db.Tx(ctx, write)
	}
	c := f.commit
	return s.db.Tx(ctx, func(tx *store.WriteTx) error {
		if replay, err := c.replay(ctx, s, tx, a); replay || err != nil {
			return err
		}
		if err := write(tx); err != nil {
			return err
		}
		result := committedFile(a, *out, c.result.Validation)
		receipt, err := json.Marshal(result)
		if err != nil {
			return err
		}
		now := s.clock()
		var id string
		err = tx.QueryRowContext(ctx, `UPDATE artifact_uploads
			SET receipt = $1, request_sha256 = $2, expires_at = $3
			WHERE id = $4 AND next_offset = size_bytes AND expires_at > $5
				AND team_id = $6 AND user_id = $7 AND receipt = '' AND aborted = 0
				AND `+memberOf("artifact_uploads.team_id", "$7")+` RETURNING id`,
			string(receipt), c.requestHash, s.db.TimeArg(now.Add(uploadReceiptLifetime)), c.id,
			s.db.TimeArg(now), a.TeamID, a.UserID).Scan(&id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM artifact_upload_parts WHERE upload_id = $1`, c.id); err != nil {
			return err
		}
		c.result = result
		return nil
	})
}
