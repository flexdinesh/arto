package posts_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
)

func (f fixture) searchRowCount(t *testing.T) int {
	t.Helper()
	query := "SELECT count(*) FROM post_search"
	if f.sqlite {
		query = "SELECT count(*) FROM posts_fts"
	}
	var n int
	if err := f.db.Read.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestContentBootstrapTransaction(t *testing.T) {
	runEngines(t, checkContentBootstrapTransaction)
}

func checkContentBootstrapTransaction(t *testing.T, f fixture) {
	ctx := t.Context()
	if err := f.svc.DeletePersona(ctx, f.other, "carol"); err != nil {
		t.Fatal(err)
	}
	svc := posts.NewService(f.db, f.env.Search, posts.Options{
		Now:    f.clock.Now,
		Events: failEvents{t},
	})
	var made posts.Post
	write := func(tx *store.WriteTx) error {
		p, err := svc.EnsureDefaultPersonaTx(ctx, tx, f.other, "Other")
		if err != nil {
			return err
		}
		made, err = svc.CreateTx(ctx, tx, posts.CreateInput{
			Actor: f.act(f.other), Persona: p.Handle, Title: "Introduction", BodyMarkdown: "Welcomepost",
		})
		return err
	}
	abort := errors.New("abort bootstrap")
	if err := f.db.Tx(ctx, func(tx *store.WriteTx) error {
		if err := write(tx); err != nil {
			return err
		}
		return abort
	}); !errors.Is(err, abort) {
		t.Fatalf("bootstrap rollback = %v, want %v", err, abort)
	}
	if _, err := svc.Get(ctx, f.act(f.other), made.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("rolled back post = %v, want ErrNotFound", err)
	}
	if p, err := svc.Personas(ctx, f.other, true); err != nil || len(p) != 0 {
		t.Errorf("personas after rollback = %v, %v", p, err)
	}
	var n int
	if err := f.db.Read.QueryRowContext(ctx, "SELECT count(*) FROM post_revisions").Scan(&n); err != nil || n != 0 {
		t.Fatalf("revisions after rollback = %d, %v", n, err)
	}
	if n := f.searchRowCount(t); n != 0 {
		t.Errorf("index after rollback = %d, want 0", n)
	}

	if err := f.db.Tx(ctx, write); err != nil {
		t.Fatal(err)
	}
	revision, err := svc.Revision(ctx, f.act(f.other), made.ID, 1)
	if err != nil || revision.Visibility != posts.VisibilityPrivate || revision.BodyMarkdown != "Welcomepost" ||
		!revision.CreatedAt.Equal(f.clock.Now()) {
		t.Errorf("committed revision = %+v, %v", revision, err)
	}
	hits, err := svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.other), Q: "welcomepost"})
	if err != nil || !slices.Equal(hitIDs(hits.Hits), []string{made.ID}) {
		t.Errorf("committed search = %v, %v", hitIDs(hits.Hits), err)
	}
}

func TestFailedRevisionRollsBackEdit(t *testing.T) {
	runEngines(t, checkFailedRevisionRollsBackEdit)
}

func checkFailedRevisionRollsBackEdit(t *testing.T, f fixture) {
	ctx := t.Context()
	p := f.create(t, posts.CreateInput{BodyMarkdown: "originaltoken"})
	// Force revision insertion to fail after the update and its search write.
	reject := `ALTER TABLE post_revisions ADD CONSTRAINT reject_edit CHECK (edit_note <> 'blocked edit')`
	if f.sqlite {
		reject = `CREATE TRIGGER reject_edit BEFORE INSERT ON post_revisions
			WHEN new.edit_note = 'blocked edit' BEGIN SELECT raise(ABORT, 'reject_edit'); END`
	}
	if _, err := f.db.Write.ExecContext(ctx, reject); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: 1,
		BodyMarkdown: ptr("replacementtoken"), EditNote: "blocked edit"})
	if err == nil || !strings.Contains(err.Error(), "insert revision") {
		t.Fatalf("update = %v, want revision failure", err)
	}
	if got, err := f.svc.Get(ctx, f.act(f.owner), p.ID); err != nil || got.Version != 1 || got.BodyMarkdown != "originaltoken" {
		t.Errorf("post after rollback = v%d %q, %v", got.Version, got.BodyMarkdown, err)
	}
	if got, err := f.svc.Revisions(ctx, f.act(f.owner), p.ID); err != nil || len(got) != 1 || got[0].Version != 1 {
		t.Errorf("revisions after rollback = %+v, %v", got, err)
	}
	for q, want := range map[string][]string{"originaltoken": {p.ID}, "replacementtoken": nil} {
		hits, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: q})
		if err != nil || !slices.Equal(hitIDs(hits.Hits), want) {
			t.Errorf("search %q after rollback = %v, %v; want %v", q, hitIDs(hits.Hits), err, want)
		}
	}
}

// failEvents fails the test on any first-publish event.
type failEvents struct{ t *testing.T }

func (f failEvents) FirstPublishedTx(context.Context, *store.WriteTx, posts.FirstPublished) error {
	f.t.Error("bootstrap emitted a first-publish event")
	return nil
}
