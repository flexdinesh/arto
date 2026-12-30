package posts_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

func textFile(name, content string) posts.ValidatedFile {
	return posts.ValidatedFile{
		FileDescriptor: posts.FileDescriptor{
			Format: posts.FormatTXT, Name: name, MIME: "text/plain", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(content))),
			SizeBytes: int64(len(content)), Lines: strings.Count(content, "\n"), ValidationVersion: 1,
		},
		Source: strings.NewReader(content),
	}
}

func filePost(t *testing.T, svc *posts.Service, a posts.Actor, visibility posts.Visibility, status posts.Status, file posts.ValidatedFile) posts.Post {
	t.Helper()
	p, err := svc.CreateFile(t.Context(), posts.CreateInput{
		Actor: a, Persona: "writer", Format: file.Format, Summary: "summarytoken", Visibility: visibility, Status: status,
	}, file)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, svc *posts.Service, a posts.Actor, id string, version int, history bool, want string) posts.FileDescriptor {
	t.Helper()
	open := svc.OpenFile
	if history {
		open = svc.OpenFileRevision
	}
	d, r, err := open(t.Context(), a, id, version)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil || string(b) != want || d.SizeBytes != int64(len(want)) || d.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(want))) {
		t.Fatalf("read got %q (%+v), %v; want %q", b, d, err, want)
	}
	return d
}

func oneFileKey(t *testing.T, env *testkit.Env, postID string, version int) string {
	t.Helper()
	var key string
	err := env.DB.Read.QueryRowContext(t.Context(), `SELECT f.storage_key FROM post_revisions r
		JOIN post_file_sources f ON f.id = r.file_source_id WHERE r.post_id = $1 AND r.version = $2`, postID, version).Scan(&key)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestTXTRevisionsAndMetadataSearch(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		owner := env.Owner(t, "author", "Author")
		reader := env.Owner(t, "reader", "Reader")
		a, member := env.Actor(owner.ID), env.Actor(reader.ID)
		env.Persona(t, owner.ID, "writer", "personatoken")
		svc := env.Posts
		legacy := posts.CreateInput{Actor: a, Persona: "writer", Format: posts.FormatTXT, Title: "Wrong source", BodyMarkdown: "legacy"}
		if _, err := svc.Create(ctx, legacy); err == nil {
			t.Fatal("legacy create accepted TXT without file validation")
		}
		v1 := filePost(t, svc, a, posts.VisibilityTeam, posts.StatusPublished, textFile("origintoken.txt", "payloadtoken\n"))
		if v1.Title != "origintoken.txt" || v1.File == nil || v1.BodyMarkdown != "" || v1.BodyText != "" || v1.BodyHTML != "" {
			t.Fatalf("unsafe post projection: %+v", v1)
		}
		if own, err := svc.Get(ctx, a, v1.ID); err != nil || own.File == nil || own.File.Name != "origintoken.txt" ||
			own.File.SHA256 != v1.File.SHA256 || own.File.SizeBytes != 13 || own.File.Lines != 1 {
			t.Fatalf("owner get: %+v, %v", own.File, err)
		}
		if _, err := svc.GetReadable(ctx, reader.ID, v1.ID); err != nil {
			t.Fatalf("web read: %v", err)
		}
		list, err := svc.ListMetadata(ctx, posts.AdminQuery{Actor: member, Scope: posts.ScopeTeam, Format: "txt"})
		if err != nil || list.Total != 1 || len(list.Posts) != 1 || list.Posts[0].ID != v1.ID {
			t.Fatalf("TXT list: %+v, %v", list, err)
		}
		stats, err := svc.Stats(ctx, a, posts.ScopeMine)
		if err != nil || stats.Posts != 1 || stats.TXT != 1 {
			t.Fatalf("TXT stats: %+v, %v", stats, err)
		}
		if _, err := svc.ListMetadata(ctx, posts.AdminQuery{Actor: a, Format: "unknown"}); err == nil {
			t.Fatal("unknown format accepted as a public filter")
		}
		readFile(t, svc, member, v1.ID, 1, false, "payloadtoken\n")
		if _, _, err := svc.OpenFileRevision(ctx, member, v1.ID, 1); !errors.Is(err, posts.ErrNotFound) {
			t.Fatalf("member history: %v", err)
		}
		rename := "renamedtoken"
		edit := posts.UpdateInput{Actor: a, ID: v1.ID, ExpectedVersion: 1, Title: &rename, PreserveSlug: true,
			CoverImageURL: ptr("/media/new.png"), CanonicalURL: ptr("https://example.com/source")}
		v2, err := svc.Update(ctx, edit)
		if err != nil || v2.Title != rename || v2.Version != 2 || v2.Slug != v1.Slug ||
			v2.CoverImageURL != "/media/new.png" || v2.CanonicalURL != "https://example.com/source" {
			t.Fatalf("metadata update: %+v, %v", v2, err)
		}
		edit.ExpectedVersion = v2.Version
		same, err := svc.Update(ctx, edit)
		if err != nil || same.Version != v2.Version || !same.UpdatedAt.Equal(v2.UpdatedAt) {
			t.Fatalf("file metadata no-op: %+v, %v", same, err)
		}
		second := textFile("replacementtoken.txt", "payloadnew\n")
		v3, err := svc.UpdateFile(ctx, posts.UpdateInput{Actor: a, ID: v1.ID, ExpectedVersion: 2}, &second)
		if err != nil || v3.Title != rename || v3.Version != 3 {
			t.Fatalf("replacement: %+v, %v", v3, err)
		}
		k1, k2, k3 := oneFileKey(t, env, v1.ID, 1), oneFileKey(t, env, v1.ID, 2), oneFileKey(t, env, v1.ID, 3)
		if k1 != k2 || k2 == k3 {
			t.Fatal("metadata must share the source, replacement must allocate a new source")
		}
		copy := filePost(t, svc, a, posts.VisibilityPrivate, posts.StatusDraft, textFile("copy.txt", "payloadnew\n"))
		if oneFileKey(t, env, copy.ID, 1) == k3 {
			t.Fatal("identical bytes shared a cross-artifact source")
		}
		if _, _, err := svc.OpenFile(ctx, member, v1.ID, 2); !errors.Is(err, posts.ErrConflict) {
			t.Fatalf("stale current read: %v", err)
		}
		if got := readFile(t, svc, a, v1.ID, 2, true, "payloadtoken\n"); got.Name != "origintoken.txt" {
			t.Fatalf("metadata-only revision changed name: %q", got.Name)
		}
		readFile(t, svc, member, v1.ID, 3, false, "payloadnew\n")

		search := func(a posts.Actor, query string, count int) {
			t.Helper()
			hits, err := env.Search.Search(ctx, posts.IndexQuery{Actor: a, Teams: true, Scope: posts.ScopeTeam,
				Format: posts.FormatTXT, Text: query, Snippets: true})
			if err != nil || len(hits) != count {
				t.Fatalf("fixture search %q: %v, %v; want %d", query, hits, err, count)
			}
			for _, h := range hits {
				if h.Snippet != "" {
					t.Fatalf("unexpected file snippet %q", h.Snippet)
				}
			}
		}
		search(member, "renamedtoken", 1)
		search(member, "summarytoken", 1)
		search(member, "replacementtoken.txt", 1)
		search(member, "personatoken", 1)
		search(member, "origintoken", 0)
		search(member, "payloadnew", 0)
		search(posts.Actor{UserID: reader.ID, TeamID: "other"}, "replacementtoken", 0)
		// Metadata search and hydration still work when the original is absent.
		if err := env.Blobs.Delete(ctx, k3); err != nil {
			t.Fatal(err)
		}
		hits, err := svc.Search(ctx, posts.SearchQuery{Actor: member, Scope: posts.ScopeTeam, Q: "replacementtoken"})
		if err != nil || len(hits.Hits) != 1 || hits.Hits[0].ID != v1.ID || hits.Hits[0].Snippet != "" ||
			hits.Hits[0].File == nil || hits.Hits[0].File.Name != "replacementtoken.txt" {
			t.Fatalf("TXT search hydration: %+v, %v", hits, err)
		}
		hits, err = svc.Search(ctx, posts.SearchQuery{Actor: member, Scope: posts.ScopeTeam, Q: "payloadnew"})
		if err != nil || len(hits.Hits) != 0 {
			t.Fatalf("TXT search surfaced source text: %+v, %v", hits, err)
		}
		if _, err := svc.UpdatePersona(ctx, owner.ID, "writer", posts.PersonaInput{Handle: "writer", Name: "newpersonatoken"}); err != nil {
			t.Fatal(err)
		}
		search(member, "newpersonatoken", 1)
		search(member, "personatoken", 0)

		if _, err := env.DB.Write.ExecContext(ctx, "UPDATE post_file_sources SET name = 'mutated.txt' WHERE post_id = $1", v1.ID); err == nil {
			t.Fatal("source descriptor accepted mutation")
		}

		// A historical descriptor from the same format still cannot be
		// moved across artifacts, and file bodies cannot enter DB text.
		for _, q := range []string{
			`UPDATE posts SET file_source_id = (SELECT file_source_id FROM posts WHERE id = $2) WHERE id = $1`,
			`UPDATE post_revisions SET file_source_id = (SELECT file_source_id FROM posts WHERE id = $2) WHERE post_id = $1`,
			`UPDATE posts SET body_text = 'leak' WHERE id = $1 AND id <> $2`,
			`UPDATE post_revisions SET body_markdown = 'leak' WHERE post_id = $1 AND post_id <> $2`,
		} {
			if _, err := env.DB.Write.ExecContext(ctx, q, v1.ID, copy.ID); err == nil {
				t.Fatalf("invalid source mutation passed: %s", q)
			}
		}
		if err := svc.Delete(ctx, member, v1.ID); !errors.Is(err, posts.ErrNotFound) {
			t.Fatalf("member delete: %v", err)
		}
		if err := svc.Delete(ctx, a, v1.ID); err != nil {
			t.Fatal(err)
		}
		search(member, "replacementtoken", 0)
		if _, _, err := svc.OpenFileRevision(ctx, a, v1.ID, 1); !errors.Is(err, posts.ErrNotFound) {
			t.Fatalf("deleted history: %v", err)
		}
	})
}

func TestFileAccessRevocation(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		admin := env.Owner(t, "admin", "Admin")
		author := env.Owner(t, "author", "Author")
		reader := env.Owner(t, "reader", "Reader")
		env.Persona(t, author.ID, "writer", "Writer")
		team := env.SharedTeam(t, admin, "Files", admin, author, reader).ID
		a, member := posts.Actor{UserID: author.ID, TeamID: team}, posts.Actor{UserID: reader.ID, TeamID: team}
		svc := env.Posts
		p := filePost(t, svc, a, posts.VisibilityLink, posts.StatusDraft, textFile("fixture.txt", "exact"))
		denied := func(a posts.Actor, v int) {
			t.Helper()
			if _, _, err := svc.OpenFile(ctx, a, p.ID, v); !errors.Is(err, posts.ErrNotFound) {
				t.Fatalf("%+v opened version %d: %v", a, v, err)
			}
		}
		denied(member, 1)
		webRead := func(user string, version int, want error) {
			t.Helper()
			_, r, err := svc.OpenReadableFile(ctx, user, p.ID, version)
			if r != nil {
				defer r.Close()
			}
			if !errors.Is(err, want) {
				t.Fatalf("web read version %d as %q: %v, want %v", version, user, err, want)
			}
			if want == nil {
				got, readErr := io.ReadAll(r)
				if readErr != nil || string(got) != "exact" {
					t.Fatalf("web source: %q, %v", got, readErr)
				}
			}
		}
		webRead("", 1, posts.ErrNotFound)
		webRead(reader.ID, 1, posts.ErrNotFound)
		webRead(author.ID, 1, nil)
		up := posts.StatusPublished
		if _, err := svc.UpdateFile(ctx, posts.UpdateInput{Actor: a, ID: p.ID, ExpectedVersion: 1, Status: &up}, nil); err != nil {
			t.Fatal(err)
		}
		readFile(t, svc, member, p.ID, 2, false, "exact")
		denied(env.Actor(reader.ID), 2)
		webRead("", 2, nil)
		webRead("", 1, posts.ErrConflict)
		if err := env.Identity.SetDisabled(ctx, admin.ID, author.ID, true); err != nil {
			t.Fatal(err)
		}
		webRead("", 2, posts.ErrNotFound)
		webRead(reader.ID, 2, nil)
		if err := env.Identity.SetDisabled(ctx, admin.ID, author.ID, false); err != nil {
			t.Fatal(err)
		}
		if err := env.Identity.SetDisabled(ctx, admin.ID, reader.ID, true); err != nil {
			t.Fatal(err)
		}
		denied(member, 2)
		if err := env.Identity.SetDisabled(ctx, admin.ID, reader.ID, false); err != nil {
			t.Fatal(err)
		}
		private := posts.VisibilityPrivate
		if _, err := svc.UpdateFile(ctx, posts.UpdateInput{Actor: a, ID: p.ID, ExpectedVersion: 2, Visibility: &private}, nil); err != nil {
			t.Fatal(err)
		}
		denied(member, 2)
		denied(member, 3)
		webRead(reader.ID, 2, posts.ErrNotFound)
		webRead("", 3, posts.ErrNotFound)
		if _, err := env.Identity.RemoveTeamMember(ctx, admin.ID, team, reader.ID, false); err != nil {
			t.Fatal(err)
		}
		public := posts.VisibilityLink
		if _, err := svc.UpdateFile(ctx, posts.UpdateInput{Actor: a, ID: p.ID, ExpectedVersion: 3, Visibility: &public}, nil); err != nil {
			t.Fatal(err)
		}
		denied(member, 4)
		filePost(t, svc, a, posts.VisibilityPrivate, posts.StatusDraft, textFile("private.txt", "private bytes"))
		if n, err := env.Identity.RemoveTeamMember(ctx, admin.ID, team, author.ID, true); err != nil || n != 1 {
			t.Fatalf("team private cleanup: %d, %v", n, err)
		}
		denied(a, 4)
		webRead("", 4, nil)
		webRead(reader.ID, 4, nil)
		if _, _, err := svc.OpenFileRevision(ctx, a, p.ID, 1); !errors.Is(err, posts.ErrNotFound) {
			t.Fatalf("removed author's history: %v", err)
		}
		env.Clock.Advance(time.Since(env.Clock.Now()) + 25*time.Hour)
		if n, err := svc.SweepFileOrphans(ctx); err != nil || n != 1 {
			t.Fatalf("sweep after team removal: %d, %v", n, err)
		}
	})
}

type fileEvents func(context.Context, *store.WriteTx, posts.FirstPublished) error

func (f fileEvents) FirstPublishedTx(ctx context.Context, tx *store.WriteTx, e posts.FirstPublished) error {
	return f(ctx, tx, e)
}

func TestFileCommitRollbackAndRetry(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployed(t, func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		owner := env.Owner(t, "author", "Author")
		env.Persona(t, owner.ID, "writer", "Writer")
		a := env.Actor(owner.ID)
		sentinel := errors.New("notification failed")
		fail, calls := true, 0
		svc := posts.NewService(env.DB, env.Search, posts.Options{Blobs: env.Blobs, Events: fileEvents(func(ctx context.Context, tx *store.WriteTx, _ posts.FirstPublished) error {
			calls++
			if fail {
				return sentinel
			}
			if calls == 2 && env.Engine == "postgres" {
				_, err := tx.ExecContext(ctx, `DO $$ BEGIN RAISE SQLSTATE '40001'; END $$`)
				return err
			}
			return nil
		})})
		in := posts.CreateInput{Actor: a, Persona: "writer", Format: posts.FormatTXT}
		if _, err := svc.CreateFile(ctx, in, textFile("rollback.txt", "first")); !errors.Is(err, sentinel) {
			t.Fatalf("rollback: %v", err)
		}
		var n int
		for _, table := range []string{"posts", "post_revisions", "post_file_sources"} {
			if err := env.DB.Read.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
				t.Fatalf("rollback left %d rows in %s, %v", n, table, err)
			}
		}
		fail = false
		p, err := svc.CreateFile(ctx, in, textFile("retry.txt", "second"))
		if err != nil {
			t.Fatal(err)
		}
		if (env.Engine == "postgres" && calls != 3) || (env.Engine == "sqlite" && calls != 2) {
			t.Fatalf("publish hook called %d times", calls)
		}
		readFile(t, svc, a, p.ID, 1, false, "second")
		env.Clock.Advance(time.Since(env.Clock.Now()) + 25*time.Hour)
		if n, err := env.Posts.SweepFileOrphans(ctx); err != nil || n != 1 {
			t.Fatalf("rollback orphans: %d, %v", n, err)
		}
	})
}

type pausedFile struct {
	io.Reader
	once   sync.Once
	ready  chan<- struct{}
	resume <-chan struct{}
}

func (f *pausedFile) Read(p []byte) (int, error) {
	f.once.Do(func() {
		close(f.ready)
		<-f.resume
	})
	return f.Reader.Read(p)
}

func TestFileConcurrentReplacement(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployed(t, func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		u := env.Owner(t, "author", "Author")
		env.Persona(t, u.ID, "writer", "Writer")
		a := env.Actor(u.ID)
		svc := env.Posts
		p := filePost(t, svc, a, posts.VisibilityPrivate, posts.StatusDraft, textFile("before.txt", "before"))
		in := posts.UpdateInput{Actor: a, ID: p.ID, ExpectedVersion: 1}
		ready, resume := make(chan struct{}), make(chan struct{})
		var unblock sync.Once
		t.Cleanup(func() { unblock.Do(func() { close(resume) }) })
		first, second := textFile("raced.txt", "raced"), textFile("winner.txt", "winner")
		first.Source = &pausedFile{Reader: first.Source, ready: ready, resume: resume}
		result := make(chan error, 1)
		go func() {
			_, err := svc.UpdateFile(ctx, in, &first)
			result <- err
		}()
		select {
		case <-ready:
		case err := <-result:
			t.Fatalf("writer exited before streaming: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("writer did not reach blob I/O")
		}
		if _, err := svc.UpdateFile(ctx, in, &second); err != nil {
			t.Fatal(err)
		}
		unblock.Do(func() { close(resume) })
		if err := <-result; !errors.Is(err, posts.ErrConflict) {
			t.Fatalf("racing put attached after change: %v", err)
		}
		readFile(t, svc, a, p.ID, 2, false, "winner")
		readFile(t, svc, a, p.ID, 1, true, "before")
		env.Clock.Advance(time.Since(env.Clock.Now()) + 25*time.Hour)
		if n, err := svc.SweepFileOrphans(ctx); err != nil || n != 1 {
			t.Fatalf("raced orphan cleanup: %d, %v", n, err)
		}
	})
}

func TestFileMissingBytesAndMetadataOnly(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		u := env.Owner(t, "author", "Author")
		env.Persona(t, u.ID, "writer", "Writer")
		a := env.Actor(u.ID)
		in := posts.CreateInput{Actor: a, Persona: "writer", Format: posts.FormatTXT, Title: "Derived Name", Status: posts.StatusDraft}
		p, err := env.Posts.CreateFile(ctx, in, textFile("", "bytes"))
		if err != nil {
			t.Fatal(err)
		}
		key := oneFileKey(t, env, p.ID, 1)
		if err := env.Blobs.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
		if _, _, err := env.Posts.OpenFile(ctx, a, p.ID, 1); !errors.Is(err, posts.ErrFileMissing) || strings.Contains(err.Error(), key) {
			t.Fatalf("missing bytes: %v", err)
		}
		published := posts.StatusPublished
		if _, err := env.Posts.Update(ctx, posts.UpdateInput{Actor: a, ID: p.ID, ExpectedVersion: 1, Status: &published}); err != nil {
			t.Fatalf("metadata update needs missing bytes: %v", err)
		}
		if d, err := env.Posts.DescribeFile(ctx, a, p.ID, 2, false); err != nil || d.Name != "derived-name.txt" {
			t.Fatalf("descriptor recovery: %+v, %v", d, err)
		}
		if _, err := env.Blobs.Stat(ctx, key); !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("status change rewrote missing bytes: %v", err)
		}
	})
}
