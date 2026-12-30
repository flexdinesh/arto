package posts_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

func uploadOK[T any](t testing.TB, value T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func uploadErrorIs(t testing.TB, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func startUpload(t testing.TB, s *posts.Service, a posts.Actor, size int64, digest string) posts.UploadProgress {
	t.Helper()
	p, err := s.BeginArtifactUpload(t.Context(), a, posts.FormatTXT, size, digest)
	return uploadOK(t, p, err)
}

func chunk(t testing.TB, s *posts.Service, a posts.Actor, id string, offset int64, data string) posts.UploadProgress {
	t.Helper()
	p, err := s.PutArtifactChunk(t.Context(), a, id, offset, base64.StdEncoding.EncodeToString([]byte(data)))
	return uploadOK(t, p, err)
}

func stageText(t testing.TB, s *posts.Service, a posts.Actor, name, text string) posts.FileSource {
	t.Helper()
	p := startUpload(t, s, a, int64(len(text)), fmt.Sprintf("%x", sha256.Sum256([]byte(text))))
	for start := 0; start < len(text); start += posts.FileChunkBytes {
		chunk(t, s, a, p.ID, int64(start), text[start:min(start+posts.FileChunkBytes, len(text))])
	}
	return posts.FileSource{Name: name, UploadID: &p.ID}
}

func requireUploadOffset(t *testing.T, err error, want int64) {
	t.Helper()
	var offset *posts.UploadOffsetError
	if !errors.As(err, &offset) || offset.NextOffset != want {
		t.Fatalf("expected next offset %d, got %v", want, err)
	}
}

func requireFileFinding(t *testing.T, err error, code string, offset int64) {
	t.Helper()
	var invalid *posts.FileRejection
	if !errors.As(err, &invalid) || invalid.Finding.Code != code ||
		(offset >= 0 && (invalid.Finding.Offset == nil || *invalid.Finding.Offset != offset)) {
		t.Fatalf("expected finding %s at %d, got %v", code, offset, err)
	}
}

func reopenedUploads(t *testing.T, env *testkit.Env, blobs *blob.Store, events posts.Events) *posts.Service {
	t.Helper()
	db := env.Reopen(t)
	index := posts.NewSQLiteIndex(db)
	if env.Engine == "postgres" {
		index = posts.NewPostgresIndex(db)
	}
	return posts.NewService(db, index, posts.Options{Blobs: blobs, Now: env.Clock.Now, Teams: true, PublicReads: true, Events: events})
}

func TestStagedUploadResumeAndRead(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		actor := env.Actor(env.Owner(t, "upload", "Upload").ID)
		env.Persona(t, actor.UserID, "writer", "Writer")
		dir := t.TempDir()
		b, err := blob.OpenFilesystem(dir)
		first := uploadOK(t, b, err)
		defer first.Close()
		s := posts.NewService(env.DB, env.Search, posts.Options{Blobs: first, Now: env.Clock.Now, Teams: true})
		part := strings.Repeat("s", posts.FileChunkBytes-1) + "\xe2"
		middle := "\x82\xac\r\n" + strings.Repeat("m", posts.FileChunkBytes-5) + "\r"
		last := "\nlast"
		content := part + middle + last
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		start := startUpload(t, s, actor, int64(len(content)), digest)
		if start.NextOffset != 0 || start.ChunkBytes != posts.FileChunkBytes || !start.ExpiresAt.Equal(env.Clock.Now().Add(time.Hour)) {
			t.Fatalf("start: %+v", start)
		}
		_, err = s.PutArtifactChunk(ctx, actor, start.ID, posts.FileChunkBytes, base64.StdEncoding.EncodeToString([]byte(middle)))
		requireUploadOffset(t, err, 0)
		for _, invalid := range []string{"@@@@", "A===", "YR==", "AA==\n", "YQ==",
			base64.StdEncoding.EncodeToString(make([]byte, posts.FileChunkBytes+1))} {
			_, err = s.PutArtifactChunk(ctx, actor, start.ID, 0, invalid)
			if err == nil {
				t.Fatal("invalid chunk was accepted")
			}
		}
		next := chunk(t, s, actor, start.ID, 0, part)
		if next.NextOffset != posts.FileChunkBytes {
			t.Fatalf("first part: %+v", next)
		}
		uploadErrorIs(t, first.Close(), nil)
		b, err = blob.OpenFilesystem(dir)
		reopened := uploadOK(t, b, err)
		defer reopened.Close()
		s = reopenedUploads(t, env, reopened, nil)
		file := posts.FileSource{Name: "original.txt", UploadID: &start.ID}
		check := posts.CheckInput{Format: posts.FormatTXT}
		_, err = s.CheckFile(ctx, actor, check, file, posts.ValidateTXT)
		requireUploadOffset(t, err, posts.FileChunkBytes)
		if again := chunk(t, s, actor, start.ID, 0, part); !reflect.DeepEqual(next, again) {
			t.Fatalf("retry progress: %+v vs %+v", next, again)
		}
		_, err = s.PutArtifactChunk(ctx, actor, start.ID, 0, base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", posts.FileChunkBytes))))
		requireUploadOffset(t, err, posts.FileChunkBytes)
		_, err = s.PutArtifactChunk(ctx, actor, start.ID, posts.FileChunkBytes-1, "YQ==")
		if err == nil {
			t.Fatal("unaligned overlap accepted")
		}
		chunk(t, s, actor, start.ID, posts.FileChunkBytes, middle)
		_, err = s.PutArtifactChunk(ctx, actor, start.ID, 2*posts.FileChunkBytes, base64.StdEncoding.EncodeToString([]byte(last+"!")))
		if err == nil {
			t.Fatal("last part overrun accepted")
		}
		progress := chunk(t, s, actor, start.ID, 2*posts.FileChunkBytes, last)
		if progress.NextOffset != int64(len(content)) {
			t.Fatal(progress)
		}
		for range 2 {
			v, err := s.CheckFile(ctx, actor, check, file, posts.ValidateTXT)
			if err != nil || !v.Valid || v.SHA256 != digest || v.ByteCount != int64(len(content)) || v.Stats.Lines == nil || *v.Stats.Lines != 3 {
				t.Fatalf("check: %+v, %v", v, err)
			}
		}
		var postsBefore, reservations int
		if err := env.DB.Read.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM posts), (SELECT count(*) FROM post_file_puts)`).Scan(&postsBefore, &reservations); err != nil || postsBefore != 0 || reservations != 0 {
			t.Fatalf("check had side effects: posts=%d, puts=%d, err=%v", postsBefore, reservations, err)
		}
		in := posts.CreateInput{Actor: actor, Persona: "writer", Format: posts.FormatTXT}
		result, err := s.CreateArtifactFile(ctx, in, file, posts.ValidateTXT)
		committed := uploadOK(t, result, err)
		result, err = s.CreateArtifactFile(ctx, in, file, posts.ValidateTXT)
		if err != nil || !reflect.DeepEqual(committed, result) {
			t.Fatalf("replay: %+v, %v", result, err)
		}
		in.Title = "Different operation"
		_, err = s.CreateArtifactFile(ctx, in, file, posts.ValidateTXT)
		uploadErrorIs(t, err, posts.ErrUploadConsumed)

		var reconstructed bytes.Buffer
		for offset := int64(0); ; {
			r, err := s.ReadArtifactFile(ctx, actor, committed.ID, 1, offset, posts.FileChunkBytes)
			data := uploadOK(t, r, err)
			decoded, err := base64.StdEncoding.DecodeString(data.DataBase64)
			reconstructed.Write(uploadOK(t, decoded, err))
			if data.Offset != offset || data.NextOffset != offset+int64(len(decoded)) ||
				data.SHA256 != digest || data.TotalBytes != int64(len(content)) || data.Version != 1 {
				t.Fatalf("range metadata incorrect at %d", offset)
			}
			offset = data.NextOffset
			if data.EOF {
				break
			}
		}
		if reconstructed.String() != content {
			t.Fatal("reconstructed source differed from original")
		}
		eof, err := s.ReadArtifactFile(ctx, actor, committed.ID, 1, int64(len(content)), 1)
		if err != nil || !eof.EOF || eof.DataBase64 != "" {
			t.Fatalf("exact EOF: %+v, %v", eof, err)
		}
		if _, err := s.ReadArtifactFile(ctx, actor, committed.ID, 1, 0, posts.FileChunkBytes+1); err == nil {
			t.Fatal("range exceeded limit")
		}
		env.Clock.Advance(15 * time.Minute)
		in.Title = ""
		_, err = s.CreateArtifactFile(ctx, in, file, posts.ValidateTXT)
		uploadErrorIs(t, err, posts.ErrUploadExpired)
		readFile(t, s, actor, committed.ID, 1, false, content)
	})
}

func TestStagedUploadValidationAndStorageFailure(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployed(t, func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		a := env.Actor(env.Owner(t, "writer", "Writer").ID)
		env.Persona(t, a.UserID, "writer", "Writer")
		var publications []string
		s := reopenedUploads(t, env, env.Blobs, fileEvents(func(_ context.Context, tx *store.WriteTx, event posts.FirstPublished) error {
			tx.AfterCommit(func() { publications = append(publications, event.Post.ID) })
			return nil
		}))
		check := posts.CheckInput{Format: posts.FormatTXT, Title: "Check"}
		in := posts.CreateInput{Actor: a, Format: posts.FormatTXT, Title: "Save", Persona: "writer"}
		empty := stageText(t, s, a, "", "")
		v, err := s.CheckFile(ctx, a, check, empty, posts.ValidateTXT)
		if err != nil || !v.Valid || v.Stats.Lines == nil || *v.Stats.Lines != 0 || v.FindingCount != 1 || v.Warnings[0].Code != "empty_file" {
			t.Fatalf("empty receipt: %+v, %v", v, err)
		}
		put, err := s.CreateArtifactFile(ctx, in, empty, posts.ValidateTXT)
		uploadOK(t, put, err)
		readFile(t, s, a, put.ID, 1, false, "")
		if _, err := s.BeginArtifactUpload(ctx, a, posts.FormatJSON, 0, ""); err == nil {
			t.Fatal("empty JSON upload accepted")
		}
		if _, err := s.BeginArtifactUpload(ctx, a, posts.FormatTXT, posts.MaxTextFileBytes+1, ""); err == nil {
			t.Fatal("declared overrun accepted")
		}
		if _, err := s.BeginArtifactUpload(ctx, a, posts.FormatTXT, 1, "not-a-digest"); err == nil {
			t.Fatal("invalid digest syntax accepted")
		}
		u := startUpload(t, s, a, 1, strings.Repeat("1", 64))
		chunk(t, s, a, u.ID, 0, "a")
		_, err = s.CheckFile(ctx, a, check, posts.FileSource{UploadID: &u.ID}, posts.ValidateTXT)
		requireFileFinding(t, err, "digest_mismatch", -1)
		_, err = s.CreateArtifactFile(ctx, in, posts.FileSource{UploadID: &u.ID}, posts.ValidateTXT)
		requireFileFinding(t, err, "digest_mismatch", -1)
		text := strings.Repeat("a", posts.FileChunkBytes-1) + "\xe2" + "secret"
		src := stageText(t, s, a, "bad.txt", text)
		_, err = s.CreateArtifactFile(ctx, in, src, posts.ValidateTXT)
		requireFileFinding(t, err, "invalid_utf8", posts.FileChunkBytes-1)
		if strings.Contains(err.Error(), "secret") {
			t.Fatal("error exposed source")
		}
		bad := "line\r\n\x00"
		_, err = s.CheckFile(ctx, a, check, posts.FileSource{Text: &bad}, posts.ValidateTXT)
		requireFileFinding(t, err, "nul_byte", 6)
		over := strings.Repeat("a", posts.FileChunkBytes+1)
		_, err = s.CheckFile(ctx, a, check, posts.FileSource{Text: &over}, posts.ValidateTXT)
		requireFileFinding(t, err, "inline_limit", -1)
		one := "a"
		_, err = s.CheckFile(ctx, a, check, posts.FileSource{Name: "../private", Text: &one}, posts.ValidateTXT)
		requireFileFinding(t, err, "unsafe_name", -1)
		_, err = s.CheckFile(ctx, a, check, posts.FileSource{Name: "name.csv", Text: &one}, posts.ValidateTXT)
		requireFileFinding(t, err, "extension_mismatch", -1)
		missingPart := stageText(t, s, a, "missing.txt", strings.Repeat("x", posts.FileChunkBytes)+"y")
		var key string
		if err := env.DB.Read.QueryRowContext(ctx, `SELECT storage_key FROM artifact_upload_parts WHERE upload_id = $1 AND byte_offset = $2`,
			*missingPart.UploadID, posts.FileChunkBytes).Scan(&key); err != nil {
			t.Fatal(err)
		}
		// Simulate loss of a later part after validation but during the
		// permanent copy. Earlier bytes were readable and may have been
		// sent to the writer before it discovers the failure.
		_, err = s.CreateArtifactFile(ctx, in, missingPart, func(c context.Context, r io.Reader) (posts.FileFacts, error) {
			facts, err := posts.ValidateTXT(c, r)
			if err == nil {
				err = env.Blobs.Delete(c, key)
			}
			return facts, err
		})
		uploadErrorIs(t, err, posts.ErrFileStorage)
		originals := 0
		for _, err := range env.Blobs.List(ctx, "artifact-files/original/") {
			uploadErrorIs(t, err, nil)
			originals++
		}
		if originals != 1 {
			t.Fatalf("partial permanent write left %d originals, want only the previous original", originals)
		}
		uploadErrorIs(t, env.Blobs.Put(ctx, key, strings.NewReader("y"), 1, blob.Meta{}), nil)
		canceled, cancel := context.WithCancel(ctx)
		defer cancel()
		_, err = s.CreateArtifactFile(canceled, in, missingPart, func(c context.Context, r io.Reader) (posts.FileFacts, error) {
			var first [1]byte
			if _, err := io.ReadFull(r, first[:]); err != nil {
				return posts.FileFacts{}, err
			}
			cancel()
			return posts.ValidateTXT(c, r)
		})
		uploadErrorIs(t, err, context.Canceled)
		failed := startUpload(t, s, a, 1, "")
		closed, err := blob.OpenFilesystem(filepath.Join(t.TempDir(), "blobs"))
		b := uploadOK(t, closed, err)
		uploadErrorIs(t, b.Close(), nil)
		badStore := posts.NewService(env.DB, env.Search, posts.Options{Blobs: b, Now: env.Clock.Now})
		_, err = badStore.PutArtifactChunk(ctx, a, failed.ID, 0, "YQ==")
		uploadErrorIs(t, err, posts.ErrFileStorage)
		if got := chunk(t, s, a, failed.ID, 0, "a"); got.NextOffset != 1 {
			t.Fatalf("failed write consumed progress: %+v", got)
		}
		var count int
		if err := env.DB.Read.QueryRowContext(ctx, `SELECT count(*) FROM posts`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("rejected saves changed posts: count=%d, err=%v", count, err)
		}
		if len(publications) != 1 || publications[0] != put.ID {
			t.Fatalf("failed saves emitted first-publish events: %v", publications)
		}
		result, err := s.CreateArtifactFile(ctx, in, missingPart, posts.ValidateTXT)
		recovered := uploadOK(t, result, err)
		result, err = s.CreateArtifactFile(ctx, in, missingPart, posts.ValidateTXT)
		replay := uploadOK(t, result, err)
		if !reflect.DeepEqual(recovered, replay) || len(publications) != 2 || publications[1] != recovered.ID {
			t.Fatalf("recovery or replay published more than once: %v", publications)
		}
	})
}

func TestStagedUploadRacesAndRevocation(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		admin := env.Owner(t, "admin", "Admin")
		writer := env.Owner(t, "writer", "Writer")
		reader := env.Owner(t, "reader", "Reader")
		env.Persona(t, writer.ID, "writer", "Writer")
		team := env.SharedTeam(t, admin, "Files", admin, writer, reader).ID
		a, other := posts.Actor{UserID: writer.ID, TeamID: team}, posts.Actor{UserID: reader.ID, TeamID: team}
		var publications atomic.Int32
		s := reopenedUploads(t, env, env.Blobs, fileEvents(func(_ context.Context, tx *store.WriteTx, _ posts.FirstPublished) error {
			tx.AfterCommit(func() { publications.Add(1) })
			return nil
		}))
		src := stageText(t, s, a, "staged.txt", "original")
		for _, wrong := range []posts.Actor{other, env.Actor(writer.ID)} {
			_, err := s.PutArtifactChunk(ctx, wrong, *src.UploadID, 0, "YQ==")
			uploadErrorIs(t, err, posts.ErrNotFound)
			uploadErrorIs(t, s.AbortArtifactUpload(ctx, wrong, *src.UploadID), posts.ErrNotFound)
		}
		in := posts.CreateInput{Actor: a, Persona: "writer", Format: posts.FormatTXT, Visibility: posts.VisibilityLink}
		type outcome struct {
			commit posts.FileCommit
			err    error
		}
		entered := make(chan struct{}, 2)
		start := make(chan struct{})
		validate := func(c context.Context, r io.Reader) (posts.FileFacts, error) {
			entered <- struct{}{}
			<-start
			return posts.ValidateTXT(c, r)
		}
		results := make(chan outcome, 2)
		for range 2 {
			go func() {
				p, err := s.CreateArtifactFile(ctx, in, src, validate)
				results <- outcome{p, err}
			}()
		}
		<-entered
		<-entered
		close(start)
		first, second := <-results, <-results
		winner := uploadOK(t, first.commit, first.err)
		if second.err != nil || !reflect.DeepEqual(winner, second.commit) || publications.Load() != 1 {
			t.Fatalf("race replay: %+v, %v; publications=%d", second.commit, second.err, publications.Load())
		}
		uploadErrorIs(t, s.AbortArtifactUpload(ctx, a, *src.UploadID), posts.ErrUploadConsumed)
		_, err := s.ReadArtifactFile(ctx, other, winner.ID, 1, 0, 2)
		uploadErrorIs(t, err, nil)
		_, err = s.ReadArtifactFile(ctx, env.Actor(reader.ID), winner.ID, 1, 0, 2)
		uploadErrorIs(t, err, posts.ErrNotFound)

		replacement := stageText(t, s, a, "replacement.txt", "replacement")
		update := posts.UpdateInput{Actor: a, ID: winner.ID, ExpectedVersion: 1}
		racing := stageText(t, s, a, "conflict.txt", "racing")
		ready, resume := make(chan struct{}), make(chan struct{})
		var unblock sync.Once
		t.Cleanup(func() { unblock.Do(func() { close(resume) }) })
		go func() {
			p, err := s.UpdateArtifactFile(ctx, update, posts.FormatTXT, &racing, func(c context.Context, r io.Reader) (posts.FileFacts, error) {
				close(ready)
				<-resume
				return posts.ValidateTXT(c, r)
			})
			results <- outcome{p, err}
		}()
		<-ready
		p, err := s.UpdateArtifactFile(ctx, update, posts.FormatTXT, &replacement, posts.ValidateTXT)
		uploadOK(t, p, err)
		unblock.Do(func() { close(resume) })
		uploadErrorIs(t, (<-results).err, posts.ErrConflict)
		p2, err := s.UpdateArtifactFile(ctx, update, posts.FormatTXT, &replacement, posts.ValidateTXT)
		if err != nil || !reflect.DeepEqual(p, p2) {
			t.Fatalf("replacement replay: %+v, %v", p2, err)
		}
		if _, err := s.CheckFile(ctx, a, posts.CheckInput{Format: posts.FormatTXT}, racing, posts.ValidateTXT); err != nil {
			t.Fatalf("conflict consumed upload: %v", err)
		}
		title := "Renamed"
		meta, err := s.UpdateArtifactFile(ctx, posts.UpdateInput{Actor: a, ID: winner.ID, ExpectedVersion: 2, Title: &title}, posts.FormatTXT, nil, nil)
		uploadOK(t, meta, err)
		if meta.Version != 3 || meta.Validation != nil {
			t.Fatal(meta)
		}
		_, err = s.ReadArtifactFile(ctx, other, winner.ID, 1, 0, 1)
		uploadErrorIs(t, err, posts.ErrConflict)
		readFile(t, s, a, winner.ID, 1, true, "original")
		readFile(t, s, a, winner.ID, 2, true, "replacement")
		readFile(t, s, a, winner.ID, 3, false, "replacement")
		if oneFileKey(t, env, winner.ID, 2) != oneFileKey(t, env, winner.ID, 3) {
			t.Fatal("metadata-only edit created another descriptor")
		}
		uploadErrorIs(t, env.Identity.SetDisabled(ctx, admin.ID, writer.ID, true), nil)
		_, err = s.CreateArtifactFile(ctx, in, src, posts.ValidateTXT)
		uploadErrorIs(t, err, posts.ErrNotFound)
		_, err = s.ReadArtifactFile(ctx, a, winner.ID, 3, 0, 1)
		uploadErrorIs(t, err, posts.ErrNotFound)
		uploadErrorIs(t, env.Identity.SetDisabled(ctx, admin.ID, writer.ID, false), nil)
		_, err = env.Identity.RemoveTeamMember(ctx, admin.ID, team, writer.ID, false)
		uploadErrorIs(t, err, nil)
		_, err = s.CreateArtifactFile(ctx, in, src, posts.ValidateTXT)
		uploadErrorIs(t, err, posts.ErrNotFound)
		_, err = s.PutArtifactChunk(ctx, a, *racing.UploadID, 0, "YQ==")
		uploadErrorIs(t, err, posts.ErrNotFound)
	})
}
