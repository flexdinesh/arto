package posts_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/blob/s3test"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestStagedUploadQuotaAndCleanup(t *testing.T) {
	t.Parallel()
	opts := teamOptions()
	opts.Start = time.Now()
	testkit.EachEngineDeployedWith(t, opts, func(t *testing.T, env *testkit.Env) {
		// Blobs carry the real time, and this subtest may have waited to run.
		env.Clock.Advance(time.Since(env.Clock.Now()))
		ctx := t.Context()
		a := env.Actor(env.Owner(t, "writer", "Writer").ID)
		env.Persona(t, a.UserID, "writer", "Writer")
		var blobs *blob.Store
		var err error
		if env.Engine == "postgres" {
			blobs, err = blob.OpenS3(ctx, s3test.Config(t))
		} else {
			blobs, err = blob.OpenFilesystem(t.TempDir())
			// A backup may refer to immutable originals but staging still
			// expires and can be collected after the interruption grace.
			dir := filepath.Join(filepath.Dir(env.SQLitePath), "backups")
			uploadErrorIs(t, os.Mkdir(dir, 0o700), nil)
			_, snapshotErr := env.DB.Write.ExecContext(ctx, `VACUUM INTO $1`, filepath.Join(dir, "arto-schema15-fixture.db"))
			uploadErrorIs(t, snapshotErr, nil)
		}
		b := uploadOK(t, blobs, err)
		defer b.Close()
		s := reopenedUploads(t, env, b, nil)
		type begun struct {
			progress posts.UploadProgress
			err      error
		}
		start, results := make(chan struct{}), make(chan begun, 6)
		for range cap(results) {
			go func() {
				<-start
				var result begun
				// Under contention a serializable transaction can exhaust
				// its retry budget. Retry that public outcome and require the
				// durable quota to hold once the writers settle.
				for range 3 {
					result.progress, result.err = s.BeginArtifactUpload(ctx, a, posts.FormatTXT, posts.FileChunkBytes+1, "")
					if !errors.Is(result.err, posts.ErrFileStorage) {
						break
					}
				}
				results <- result
			}()
		}
		close(start)
		var live []posts.UploadProgress
		for range cap(results) {
			result := <-results
			if result.err == nil {
				live = append(live, result.progress)
			} else {
				uploadErrorIs(t, result.err, posts.ErrUploadQuota)
			}
		}
		if len(live) != 4 {
			t.Fatalf("quota admitted %d incomplete uploads", len(live))
		}
		first := strings.Repeat("a", posts.FileChunkBytes)
		chunk(t, s, a, live[0].ID, 0, first)
		chunk(t, s, a, live[1].ID, 0, first)
		uploadErrorIs(t, s.AbortArtifactUpload(ctx, a, live[0].ID), nil)
		uploadErrorIs(t, s.AbortArtifactUpload(ctx, a, live[0].ID), nil)
		replacement := startUpload(t, s, a, 100, "")
		chunk(t, s, a, live[1].ID, posts.FileChunkBytes, "c")
		startUpload(t, s, a, 100, "") // a complete upload also frees its slot

		const orphan = "artifact-files/staging/0123456789abcdef0123456789abcdef"
		uploadErrorIs(t, b.Put(ctx, orphan, strings.NewReader("orphan"), 6, blob.Meta{}), nil)
		const keep = "artifact-files/original/0123456789abcdef0123456789abcdef"
		uploadErrorIs(t, b.Put(ctx, keep, strings.NewReader("original"), 8, blob.Meta{}), nil)

		// Abort while validation is off-transaction. Save must fail even
		// when the validator has already read all bytes successfully.
		file := stageText(t, s, a, "abort.txt", "")
		validate := func(c context.Context, r io.Reader) (posts.FileFacts, error) {
			facts, err := posts.ValidateTXT(c, r)
			if err == nil {
				err = s.AbortArtifactUpload(c, a, *file.UploadID)
			}
			return facts, err
		}
		in := posts.CreateInput{Actor: a, Persona: "writer", Format: posts.FormatTXT}
		_, err = s.CreateArtifactFile(ctx, in, file, validate)
		uploadErrorIs(t, err, posts.ErrUploadAborted)

		s = reopenedUploads(t, env, b, nil)
		sweep := func(want int) {
			t.Helper()
			n, err := s.SweepArtifactUploads(ctx)
			if err != nil || n != want {
				t.Fatalf("sweep=%d, %v; want %d", n, err, want)
			}
		}
		sweep(0)
		env.Clock.Advance(time.Hour)
		_, err = s.PutArtifactChunk(ctx, a, replacement.ID, 0, "YQ==")
		uploadErrorIs(t, err, posts.ErrUploadExpired)
		sweep(0) // removed records, kept recently written keys
		env.Clock.Advance(time.Hour + time.Minute)
		sweep(4) // aborted first part, both expired parts and orphan
		sweep(0)
		if _, err := b.Stat(ctx, orphan); !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("staging orphan survived: %v", err)
		}
		if _, err := b.Stat(ctx, keep); err != nil {
			t.Fatalf("staging sweep touched original: %v", err)
		}
	})
}
