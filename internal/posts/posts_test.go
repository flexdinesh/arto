package posts_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

// fixture has two owners, with personas "alice" and "carol".
type fixture struct {
	env        *testkit.Env
	svc        *posts.Service
	ids        *identity.Service
	db         *store.DB
	clock      *testkit.Clock
	owner      string
	other      string
	sqlitePath string
	// local is the fixture's product mode: the local harness has no public
	// reads. Branch on it, not on the engine, for mode behavior.
	local bool
	// sqlite is the fixture's engine, for test setup that differs by
	// engine (raw SQL against engine-specific tables).
	sqlite bool
}

// newEnvFixture adds the two owners, created the way env's mode does, to env.
func newEnvFixture(t *testing.T, env *testkit.Env) fixture {
	t.Helper()
	owner := env.Owner(t, "owner", "Owner")
	other := env.Owner(t, "other", "Other")
	return fixtureWith(t, env, owner, other)
}

// newFixture builds the deployed fixture on a fresh Postgres database, for
// Postgres-only behavior.
func newFixture(t *testing.T) fixture {
	t.Helper()
	return newEnvFixture(t, testkit.New(t, fixtureOptions()))
}

func fixtureOptions() testkit.Options {
	return testkit.Options{Start: time.Date(2026, 1, 2, 3, 4, 5, 654321000, time.UTC)}
}

// teamOptions is fixtureOptions with teams on.
func teamOptions() testkit.Options {
	o := fixtureOptions()
	o.Teams = true
	return o
}

// newSQLiteFixture builds the local fixture on a fresh SQLite database.
func newSQLiteFixture(t *testing.T) fixture {
	t.Helper()
	return newEnvFixture(t, testkit.NewSQLite(t, fixtureOptions()))
}

func fixtureWith(t *testing.T, env *testkit.Env, owner, other identity.User) fixture {
	t.Helper()
	f := fixture{env: env, svc: env.Posts, ids: env.Identity, db: env.DB, clock: env.Clock, owner: owner.ID, other: other.ID,
		sqlitePath: env.SQLitePath, local: env.Local, sqlite: env.Engine == "sqlite"}
	f.persona(t, f.owner, "alice", "Alice A")
	f.persona(t, f.other, "carol", "Carol")
	return f
}

// act is userID acting in the installation team.
func (f fixture) act(userID string) posts.Actor { return f.env.Actor(userID) }

// runContentBoundary runs check on a local SQLite fixture (testkit.Each).
func runContentBoundary(t *testing.T, check func(*testing.T, fixture)) {
	t.Helper()
	t.Parallel()
	testkit.EachWith(t, fixtureOptions(), func(t *testing.T, env *testkit.Env) {
		check(t, newEnvFixture(t, env))
	})
}

// runEngines runs check on a deployed Postgres fixture and a local SQLite
// fixture (testkit.EachEngineWith): only for the Postgres-required set, the
// SearchIndex contract and invariants under concurrent or rolled-back
// writes (ADR 0032).
func runEngines(t *testing.T, check func(*testing.T, fixture)) {
	t.Helper()
	t.Parallel()
	testkit.EachEngineWith(t, fixtureOptions(), func(t *testing.T, env *testkit.Env) {
		check(t, newEnvFixture(t, env))
	})
}

// runEnginesTeams runs check on deployed fixtures with teams on, on both
// engines (for capability contracts such as the SearchIndex).
func runEnginesTeams(t *testing.T, check func(*testing.T, fixture)) {
	t.Helper()
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		check(t, newEnvFixture(t, env))
	})
}

// runDeployed runs check on a deployed SQLite fixture (public reads on;
// testkit.EachDeployed).
func runDeployed(t *testing.T, check func(*testing.T, fixture)) {
	t.Helper()
	t.Parallel()
	testkit.EachDeployedWith(t, fixtureOptions(), func(t *testing.T, env *testkit.Env) {
		check(t, newEnvFixture(t, env))
	})
}

// Postgres has multiple write connections in one pool. Open a second pool
// for SQLite so the test exercises contention at the database file.
func (f fixture) secondWriter(t *testing.T) *posts.Service {
	t.Helper()
	if f.sqlitePath == "" {
		return f.svc
	}
	db, err := store.OpenSQLite(t.Context(), f.sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return posts.NewService(db, posts.NewSQLiteIndex(db), posts.Options{Now: f.clock.Now})
}

func ptr[T any](v T) *T { return &v }

func (f fixture) persona(t *testing.T, ownerID, handle, name string) posts.Persona {
	t.Helper()
	return f.env.Persona(t, ownerID, handle, name)
}

// create creates a post, defaulting to the owner writing as "alice".
func (f fixture) create(t *testing.T, in posts.CreateInput) posts.Post {
	t.Helper()
	if in.Actor.UserID == "" {
		in.Actor = f.act(f.owner)
	}
	if in.Persona == "" {
		in.Persona = "alice"
	}
	return f.env.Post(t, in)
}

func assertValidation(t *testing.T, err error, field string) {
	t.Helper()
	var ve *posts.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want ValidationError on %s", err, field)
	}
	if ve.Field != field {
		t.Fatalf("field = %q, want %q (%v)", ve.Field, field, err)
	}
}

func TestCreate(t *testing.T) {
	runContentBoundary(t, checkCreate)
}

func checkCreate(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{
		Persona:      "@Alice",
		Via:          "pat:laptop",
		Title:        "  Hello,   World! ",
		BodyMarkdown: "# Intro\n\nSome **bold** text with `code`.",
	})
	if len(p.ID) != 12 || strings.Trim(p.ID, "abcdefghijklmnopqrstuvwxyz234567") != "" {
		t.Errorf("id = %q", p.ID)
	}
	if p.Title != "Hello, World!" || p.Slug != "hello-world" {
		t.Errorf("title=%q slug=%q", p.Title, p.Slug)
	}
	if p.Status != posts.StatusPublished || p.Version != 1 {
		t.Errorf("status=%s version=%d", p.Status, p.Version)
	}
	if !p.PublishedAt.Equal(f.clock.Now()) || !p.CreatedAt.Equal(f.clock.Now()) {
		t.Errorf("times: %v %v", p.PublishedAt, p.CreatedAt)
	}
	if p.Persona.Handle != "alice" || p.Persona.Name != "Alice A" || p.Persona.Archived || p.Persona.CreatedAt.IsZero() {
		t.Errorf("persona = %+v", p.Persona)
	}
	if !strings.Contains(p.BodyHTML, "<strong>bold</strong>") || p.BodyText != "Intro Some bold text with code." {
		t.Errorf("html=%q text=%q", p.BodyHTML, p.BodyText)
	}
	if p.WordCount != 6 || p.ReadingMinutes != 1 {
		t.Errorf("words=%d minutes=%d", p.WordCount, p.ReadingMinutes)
	}
	got, err := f.svc.Get(ctx, f.act(f.owner), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.BodyHTML != p.BodyHTML || got.Persona != p.Persona {
		t.Errorf("Get mismatch: %+v", got)
	}
	revs, err := f.svc.Revisions(ctx, f.act(f.owner), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 || revs[0].Version != 1 || revs[0].Title != p.Title || revs[0].Via != "pat:laptop" {
		t.Errorf("revisions = %+v", revs)
	}
}

func TestCreateValidation(t *testing.T) {
	runContentBoundary(t, checkCreateValidation)
}

func checkCreateValidation(t *testing.T, f fixture) {
	ctx := context.Background()
	base := posts.CreateInput{Actor: f.act(f.owner), Persona: "alice", Title: "Fixture artifact", BodyMarkdown: "body"}
	cases := []struct {
		field string
		mod   func(*posts.CreateInput)
	}{
		{"user", func(in *posts.CreateInput) { in.Actor.UserID = "" }},
		{"team", func(in *posts.CreateInput) { in.Actor.TeamID = "" }},
		{"persona", func(in *posts.CreateInput) { in.Persona = "" }},
		{"persona", func(in *posts.CreateInput) { in.Persona = "nobody" }},
		{"persona", func(in *posts.CreateInput) { in.Persona = "carol" }}, // another owner's
		{"via", func(in *posts.CreateInput) { in.Via = strings.Repeat("v", 129) }},
		{"body_markdown", func(in *posts.CreateInput) { in.BodyMarkdown = "   " }},
		{"body_markdown", func(in *posts.CreateInput) { in.BodyMarkdown = strings.Repeat("x", 100_001) }},
		{"title", func(in *posts.CreateInput) { in.Title = strings.Repeat("t", 201) }},
		{"summary", func(in *posts.CreateInput) { in.Summary = strings.Repeat("s", 301) }},
		{"cover_image_url", func(in *posts.CreateInput) { in.CoverImageURL = "javascript:alert(1)" }},
		{"canonical_url", func(in *posts.CreateInput) { in.CanonicalURL = "/media/abc.png" }},
		{"status", func(in *posts.CreateInput) { in.Status = "archived" }},
	}
	for _, tc := range cases {
		in := base
		tc.mod(&in)
		_, err := f.svc.Create(ctx, in)
		assertValidation(t, err, tc.field)
	}
	// Valid edge cases.
	in := base
	in.CoverImageURL = "/media/0123456789abcdef01234567.png"
	in.CanonicalURL = "https://example.com/post"
	if _, err := f.svc.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
}

func TestUpdatePartialAndVersioning(t *testing.T) {
	runContentBoundary(t, checkUpdatePartialAndVersioning)
}

func checkUpdatePartialAndVersioning(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{
		Title: "First", Summary: "sum", BodyMarkdown: "body one",
		CoverImageURL: "https://x.test/c.png",
	})
	f.clock.Advance(time.Minute)

	// Omitted fields stay; set fields change, including to empty.
	u, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: 1, Summary: ptr(""), BodyMarkdown: ptr("body *two*"), EditNote: "fix"})
	if err != nil {
		t.Fatal(err)
	}
	if u.Version != 2 || u.Title != "First" || u.Summary != "" || u.CoverImageURL != "https://x.test/c.png" {
		t.Errorf("updated = %+v", u)
	}
	if !strings.Contains(u.BodyHTML, "<em>two</em>") {
		t.Errorf("html=%q", u.BodyHTML)
	}
	if !u.UpdatedAt.Equal(f.clock.Now()) || !u.CreatedAt.Equal(p.CreatedAt) || !u.PublishedAt.Equal(p.PublishedAt) {
		t.Errorf("times: %+v", u)
	}
	if u.Slug != "first" {
		t.Errorf("slug = %q", u.Slug)
	}

	// Title change re-derives slug.
	u, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Title: ptr("Second Title")})
	if err != nil {
		t.Fatal(err)
	}
	if u.Slug != "second-title" || u.Version != 3 {
		t.Errorf("updated = %+v", u)
	}
	// Explicit slug wins.
	if u, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Slug: ptr("My Slug")}); err != nil || u.Slug != "my-slug" {
		t.Fatalf("slug=%q err=%v", u.Slug, err)
	}

	// Stale expected version conflicts and changes nothing.
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: 1, Title: ptr("nope")})
	if !errors.Is(err, posts.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	cur, err := f.svc.Get(ctx, f.act(f.owner), p.ID)
	if err != nil || cur.Title != "Second Title" || cur.Version != 4 {
		t.Fatalf("after conflict: %+v %v", cur, err)
	}

	revs, err := f.svc.Revisions(ctx, f.act(f.owner), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 4 || revs[0].Version != 4 || revs[3].Version != 1 {
		t.Fatalf("revisions = %+v", revs)
	}
	r2, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if r2.EditNote != "fix" || r2.BodyMarkdown != "body *two*" || r2.Summary != "" {
		t.Errorf("rev2 = %+v", r2)
	}
	if _, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 99); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestUpdateErrors(t *testing.T) {
	runContentBoundary(t, checkUpdateErrors)
}

func checkUpdateErrors(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{})
	if _, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: "missing", Title: ptr("x")}); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	// An update that changes nothing is rejected, not a new version.
	_, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, EditNote: "no fields"})
	assertValidation(t, err, "update")
	if got, err := f.svc.Get(ctx, f.act(f.owner), p.ID); err != nil || got.Version != p.Version {
		t.Errorf("empty update bumped the version: %+v, %v", got, err)
	}
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, BodyMarkdown: ptr("")})
	assertValidation(t, err, "body_markdown")
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Status: ptr(posts.Status("x"))})
	assertValidation(t, err, "status")
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: -1})
	assertValidation(t, err, "expected_version")
}

func TestStatusAndVisibility(t *testing.T) {
	runContentBoundary(t, checkStatusAndVisibility)
}

func checkStatusAndVisibility(t *testing.T, f fixture) {
	ctx := context.Background()
	d := f.create(t, posts.CreateInput{Title: "secret draft", BodyMarkdown: "zanzibar", Status: posts.StatusDraft})
	if !d.PublishedAt.IsZero() {
		t.Fatalf("draft published_at = %v", d.PublishedAt)
	}
	if _, err := f.svc.GetReadable(ctx, f.other, d.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("GetReadable(other draft) err = %v", err)
	}
	if page, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner)}); err != nil || len(page.Posts) != 0 {
		t.Errorf("feed = %+v %v", page, err)
	}
	if res, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "zanzibar"}); err != nil || len(res.Hits) != 0 {
		t.Errorf("search = %+v %v", res, err)
	}

	f.clock.Advance(time.Hour)
	pub, err := f.svc.SetStatus(ctx, f.act(f.owner), d.ID, posts.StatusPublished, "web")
	if err != nil {
		t.Fatal(err)
	}
	firstPublish := f.clock.Now()
	if !pub.PublishedAt.Equal(firstPublish) || pub.Version != 2 {
		t.Errorf("published = %+v", pub)
	}
	if res, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "zanzibar"}); err != nil || len(res.Hits) != 1 {
		t.Errorf("search after publish = %+v %v", res, err)
	}

	// Same status is a no-op.
	same, err := f.svc.SetStatus(ctx, f.act(f.owner), d.ID, posts.StatusPublished, "web")
	if err != nil || same.Version != 2 {
		t.Errorf("noop = %+v %v", same, err)
	}

	f.clock.Advance(time.Hour)
	if _, err := f.svc.SetStatus(ctx, f.act(f.owner), d.ID, posts.StatusDraft, "web"); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Hour)
	re, err := f.svc.SetStatus(ctx, f.act(f.owner), d.ID, posts.StatusPublished, "web")
	if err != nil {
		t.Fatal(err)
	}
	if !re.PublishedAt.Equal(firstPublish) || re.Version != 4 {
		t.Errorf("republished = %+v, published_at should stay %v", re, firstPublish)
	}
	revs, err := f.svc.Revisions(ctx, f.act(f.owner), d.ID)
	if err != nil || len(revs) != 4 || revs[0].Status != posts.StatusPublished || revs[1].Status != posts.StatusDraft {
		t.Errorf("revisions = %+v %v", revs, err)
	}
	if _, err := f.svc.SetStatus(ctx, f.act(f.owner), d.ID, "bogus", "web"); err == nil {
		t.Error("bogus status accepted")
	}
	if _, err := f.svc.SetStatus(ctx, f.act(f.owner), "missing", posts.StatusDraft, "web"); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestFeedKeysetPagination(t *testing.T) {
	runContentBoundary(t, checkFeedKeysetPagination)
}

func checkFeedKeysetPagination(t *testing.T, f fixture) {
	ctx := context.Background()
	var want []string
	// Groups of posts share a published_at timestamp to exercise the id tiebreak.
	for i := range 23 {
		if i%5 == 0 {
			f.clock.Advance(time.Second)
		}
		p := f.create(t, posts.CreateInput{Title: fmt.Sprintf("post %d", i)})
		want = append(want, p.ID)
	}
	f.create(t, posts.CreateInput{Title: "draft", Status: posts.StatusDraft})

	var got []string
	cursor := ""
	pages := 0
	for {
		page, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner), Cursor: cursor, Limit: 4})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, p := range page.Posts {
			got = append(got, p.ID)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
		if pages > 20 {
			t.Fatal("pagination did not terminate")
		}
	}
	if pages != 6 {
		t.Errorf("pages = %d", pages)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d posts, want %d", len(got), len(want))
	}
	seen := map[string]bool{}
	for _, id := range got {
		if seen[id] {
			t.Fatalf("duplicate %s", id)
		}
		seen[id] = true
	}
	// Newest first: the last created group comes first.
	page, _ := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner)})
	for i := 1; i < len(page.Posts); i++ {
		a, b := page.Posts[i-1], page.Posts[i]
		if a.PublishedAt.Before(b.PublishedAt) || (a.PublishedAt.Equal(b.PublishedAt) && a.ID < b.ID) {
			t.Fatalf("order broken at %d", i)
		}
	}
	if len(page.Posts) != 20 {
		t.Errorf("default limit = %d", len(page.Posts))
	}
	if page, _ := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner), Limit: 1000}); len(page.Posts) != 23 {
		t.Errorf("max limit = %d", len(page.Posts))
	}

	for _, bad := range []string{"!!!", "bm90LWEtY3Vyc29y", "MTIz"} {
		_, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner), Cursor: bad})
		assertValidation(t, err, "cursor")
	}
}

func TestFeedFilters(t *testing.T) {
	runContentBoundary(t, checkFeedFilters)
}

func checkFeedFilters(t *testing.T, f fixture) {
	ctx := context.Background()
	f.persona(t, f.owner, "bob", "Bob")
	a := f.create(t, posts.CreateInput{Persona: "alice"})
	f.create(t, posts.CreateInput{Persona: "bob"})
	f.create(t, posts.CreateInput{Persona: "alice", Status: posts.StatusDraft})

	page, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner)})
	if err != nil || len(page.Posts) != 2 {
		t.Fatalf("feed = %d %v", len(page.Posts), err)
	}
	page, err = f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner), Persona: "alice"})
	if err != nil || len(page.Posts) != 1 || page.Posts[0].ID != a.ID {
		t.Fatalf("persona feed (draft leaked?) = %+v %v", page, err)
	}

	personas, err := f.svc.Personas(ctx, f.owner, false)
	if err != nil || len(personas) != 2 || personas[0].Handle != "alice" || personas[0].PostCount != 2 || personas[1].PostCount != 1 {
		t.Errorf("personas = %+v %v", personas, err)
	}
	st, err := f.svc.Stats(ctx, f.act(f.owner), posts.ScopeMine)
	if err != nil {
		t.Fatal(err)
	}
	if st.Posts != 3 || st.Published != 2 || st.Drafts != 1 || st.Personas != 2 || st.LastPostAt.IsZero() {
		t.Errorf("stats = %+v", st)
	}
}

func TestSearch(t *testing.T) {
	runContentBoundary(t, checkSearch)
}

func checkSearch(t *testing.T, f fixture) {
	ctx := context.Background()
	inBody := f.create(t, posts.CreateInput{Title: "Unrelated", BodyMarkdown: "We tuned the <b>sqlite</b> & WAL settings for sqlite."})
	inTitle := f.create(t, posts.CreateInput{Title: "SQLite tips", BodyMarkdown: "Some notes on databases."})
	f.create(t, posts.CreateInput{Title: "Other", BodyMarkdown: "nothing here"})

	res, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "sqli"})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(res.Hits); len(got) != 2 || !slices.Contains(got, inTitle.ID) || !slices.Contains(got, inBody.ID) {
		t.Fatalf("hits = %+v", res.Hits)
	}
	bodyHit := res.Hits[slices.Index(hitIDs(res.Hits), inBody.ID)]
	snip := bodyHit.Snippet
	if !strings.Contains(snip, "<mark>sqlite</mark>") || !strings.Contains(snip, "&amp;") || strings.Contains(snip, "<b>") {
		t.Errorf("snippet = %q", snip)
	}
	if bodyHit.Title != "Unrelated" || bodyHit.Persona.Handle != "alice" {
		t.Errorf("hit post = %+v", bodyHit.Post)
	}

	// Multiple terms AND together; FTS syntax is neutralized.
	for q, n := range map[string]int{
		"sqlite wal":        1,
		`"sqlite" OR other`: 0,
		"NEAR(sqlite":       0,
		"(sqlite)":          2,
		"* - :":             0,
		"":                  0,
		"tuned^ sql*":       1,
	} {
		res, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: q})
		if err != nil {
			t.Fatalf("q=%q: %v", q, err)
		}
		if len(res.Hits) != n {
			t.Errorf("q=%q hits=%d want %d", q, len(res.Hits), n)
		}
	}

	_, err = f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "x", Cursor: "@@"})
	assertValidation(t, err, "cursor")
}

func TestSearchSnippetIgnoresControlChars(t *testing.T) {
	runContentBoundary(t, checkSearchSnippetIgnoresControlChars)
}

func checkSearchSnippetIgnoresControlChars(t *testing.T, f fixture) {
	f.create(t, posts.CreateInput{BodyMarkdown: "needle \x03\x03 foo \x02 bar"})
	res, err := f.svc.Search(context.Background(), posts.SearchQuery{Actor: f.act(f.owner), Q: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %d", len(res.Hits))
	}
	snip := res.Hits[0].Snippet
	if strings.Count(snip, "<mark>") != 1 || strings.Count(snip, "</mark>") != 1 || !strings.Contains(snip, "<mark>needle</mark>") {
		t.Errorf("snippet = %q", snip)
	}
}

func TestAdminList(t *testing.T) {
	runContentBoundary(t, checkAdminList)
}

func checkAdminList(t *testing.T, f fixture) {
	ctx := context.Background()
	f.persona(t, f.owner, "bob", "Bob")
	b := f.create(t, posts.CreateInput{Persona: "bob", Title: "Banana"})
	f.clock.Advance(time.Second)
	a := f.create(t, posts.CreateInput{Persona: "alice", Title: "apple", Status: posts.StatusDraft})
	f.clock.Advance(time.Second)
	c := f.create(t, posts.CreateInput{Persona: "alice", Title: "Cherry pie", BodyMarkdown: "baking"})
	f.clock.Advance(time.Second)
	if _, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: b.ID, Summary: ptr("touched")}); err != nil {
		t.Fatal(err)
	}

	ids := func(ps []posts.Post) []string {
		var out []string
		for _, p := range ps {
			out = append(out, p.ID)
		}
		return out
	}
	cases := []struct {
		q     posts.AdminQuery
		want  []string
		total int
	}{
		{posts.AdminQuery{Actor: f.act(f.owner)}, []string{b.ID, c.ID, a.ID}, 3},
		{posts.AdminQuery{Actor: f.act(f.owner), Sort: "created"}, []string{c.ID, a.ID, b.ID}, 3},
		{posts.AdminQuery{Actor: f.act(f.owner), Sort: "title"}, []string{a.ID, b.ID, c.ID}, 3},
		{posts.AdminQuery{Actor: f.act(f.owner), Sort: "published"}, []string{c.ID, b.ID, a.ID}, 3},
		{posts.AdminQuery{Actor: f.act(f.owner), Status: "draft"}, []string{a.ID}, 1},
		{posts.AdminQuery{Actor: f.act(f.owner), Persona: "alice", Sort: "title"}, []string{a.ID, c.ID}, 2},
		{posts.AdminQuery{Actor: f.act(f.owner), Q: "bak"}, []string{c.ID}, 1},
		{posts.AdminQuery{Actor: f.act(f.owner), Sort: "title", Offset: 1, Limit: 1}, []string{b.ID}, 3},
	}
	for _, tc := range cases {
		page, err := f.svc.AdminList(ctx, tc.q)
		if err != nil {
			t.Fatalf("%+v: %v", tc.q, err)
		}
		if got := ids(page.Posts); !slices.Equal(got, tc.want) || page.Total != tc.total {
			t.Errorf("%+v: got %v total %d, want %v total %d", tc.q, got, page.Total, tc.want, tc.total)
		}
	}
	_, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Sort: "id; DROP TABLE posts"})
	assertValidation(t, err, "sort")
	_, err = f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Status: "x"})
	assertValidation(t, err, "status")
}

func TestDelete(t *testing.T) {
	runContentBoundary(t, checkDelete)
}

func checkDelete(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{Title: "doomed", BodyMarkdown: "quixotic"})
	keep := f.create(t, posts.CreateInput{Title: "keeper"})
	if _, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Title: ptr("doomed 2")}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, f.act(f.owner), p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Get(ctx, f.act(f.owner), p.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("Get err = %v", err)
	}
	if _, err := f.svc.Revisions(ctx, f.act(f.owner), p.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("Revisions err = %v", err)
	}
	var n int
	if err := f.db.Read.QueryRowContext(ctx, "SELECT count(*) FROM post_revisions WHERE post_id = $1", p.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("deleted revisions = %d, %v", n, err)
	}
	if n := f.searchRowCount(t); n != 1 {
		t.Errorf("indexed posts = %d, want 1", n)
	}
	if res, _ := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "quixotic"}); len(res.Hits) != 0 {
		t.Error("deleted post still searchable")
	}
	if _, err := f.svc.Get(ctx, f.act(f.owner), keep.ID); err != nil {
		t.Errorf("other post: %v", err)
	}
	if err := f.svc.Delete(ctx, f.act(f.owner), p.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("second delete err = %v", err)
	}
}

func TestRerenderStale(t *testing.T) {
	runContentBoundary(t, checkRerenderStale)
}

func checkRerenderStale(t *testing.T, f fixture) {
	ctx := context.Background()
	// One post per format, including Markdown saved without its title heading.
	p := f.create(t, posts.CreateInput{BodyMarkdown: "fresh **content** wombat"})
	deckPost := f.create(t, posts.CreateInput{BodyMarkdown: deck, Format: posts.FormatSlides})
	html := f.create(t, posts.CreateInput{Format: posts.FormatHTML, ArtifactHTML: artifactSource, BodyMarkdown: "Readable explanation"})
	doc := f.create(t, posts.CreateInput{Format: posts.FormatMarkdown, BodyMarkdown: "# **Runbook**\n\nFollow the steps."})
	saved := []posts.Post{p, deckPost, html, doc}
	if n, err := f.svc.RerenderStale(ctx); err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for _, post := range saved {
		_, err := f.db.Write.ExecContext(ctx,
			`UPDATE posts SET render_version = $1, body_html = 'old', body_text = 'old' WHERE id = $2`,
			markdown.Version-1, post.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	n, err := f.svc.RerenderStale(ctx)
	if err != nil || n != len(saved) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for _, want := range saved {
		got, err := f.svc.Get(ctx, f.act(f.owner), want.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.BodyHTML != want.BodyHTML || got.BodyText != want.BodyText || got.WordCount != want.WordCount ||
			got.Title != want.Title || got.Slug != want.Slug || got.Version != want.Version ||
			got.BodyMarkdown != want.BodyMarkdown || got.ArtifactHTML != want.ArtifactHTML || got.Slides() != want.Slides() {
			t.Errorf("rerendered = %+v, want %+v", got, want)
		}
	}
	if res, _ := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "wombat"}); len(res.Hits) != 1 {
		t.Error("search not refreshed")
	}
}

func TestConcurrentCreates(t *testing.T) {
	runEngines(t, checkConcurrentCreates)
}

func checkConcurrentCreates(t *testing.T, f fixture) {
	ctx := context.Background()
	for i := range 4 {
		f.persona(t, f.owner, fmt.Sprintf("user%d", i), fmt.Sprintf("User %d", i))
	}
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := range 32 {
		wg.Go(func() {
			_, err := f.svc.Create(ctx, posts.CreateInput{
				Actor: f.act(f.owner), Persona: fmt.Sprintf("user%d", i%4), Title: "Concurrent artifact", BodyMarkdown: "concurrent",
			})
			errs <- err
		})
		wg.Go(func() {
			_, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner)})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	st, err := f.svc.Stats(ctx, f.act(f.owner), posts.ScopeMine)
	if err != nil || st.Posts != 32 || st.Personas != 5 {
		t.Errorf("stats = %+v %v", st, err)
	}
}

// Two editors holding the same version race: exactly one update wins, the
// other sees the conflict instead of overwriting it.
func TestConcurrentUpdatesSameVersion(t *testing.T) {
	runEngines(t, checkConcurrentUpdatesSameVersion)
}

func checkConcurrentUpdatesSameVersion(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{Title: "contended"})
	writers := []*posts.Service{f.svc, f.secondWriter(t)}
	for round := range 5 {
		cur, err := f.svc.Get(ctx, f.act(f.owner), p.ID)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range 2 {
			wg.Go(func() {
				_, errs[i] = writers[i].Update(ctx, posts.UpdateInput{
					Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: cur.Version,
					Title: ptr(fmt.Sprintf("round %d editor %d", round, i)),
				})
			})
		}
		wg.Wait()
		var won, conflicted int
		for _, err := range errs {
			switch {
			case err == nil:
				won++
			case errors.Is(err, posts.ErrConflict):
				conflicted++
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if won != 1 || conflicted != 1 {
			t.Fatalf("round %d: %d won, %d conflicted; want 1 and 1", round, won, conflicted)
		}
		got, err := f.svc.Get(ctx, f.act(f.owner), p.ID)
		if err != nil || got.Version != cur.Version+1 {
			t.Fatalf("round %d: version = %d %v, want %d", round, got.Version, err, cur.Version+1)
		}
	}
}

// Two creates of the same handle race: one persona exists afterwards and the
// loser gets ErrConflict.
func TestConcurrentPersonaCreatesSameHandle(t *testing.T) {
	runEngines(t, checkConcurrentPersonaCreatesSameHandle)
}

func checkConcurrentPersonaCreatesSameHandle(t *testing.T, f fixture) {
	ctx := context.Background()
	for round := range 5 {
		handle := fmt.Sprintf("twin%d", round)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range 2 {
			wg.Go(func() {
				_, errs[i] = f.svc.CreatePersona(ctx, f.owner, posts.PersonaInput{Handle: handle, Name: "Twin"})
			})
		}
		wg.Wait()
		var won, conflicted int
		for _, err := range errs {
			switch {
			case err == nil:
				won++
			case errors.Is(err, posts.ErrConflict):
				conflicted++
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if won != 1 || conflicted != 1 {
			t.Fatalf("round %d: %d won, %d conflicted; want 1 and 1", round, won, conflicted)
		}
	}
	ps, err := f.svc.Personas(ctx, f.owner, true)
	if err != nil || len(ps) != 6 {
		t.Fatalf("personas = %d %v, want alice + 5 twins", len(ps), err)
	}
}

func TestExcerpt(t *testing.T) {
	t.Parallel()
	p := posts.Post{BodyHTML: "<p>" + strings.Repeat("word ", 100) + "</p>"}
	ex := p.Excerpt()
	if !strings.HasSuffix(ex, "…") || len([]rune(ex)) > 201 || strings.Contains(ex, "wor…") {
		t.Errorf("excerpt = %q", ex)
	}
	p.Summary = "given"
	if p.Excerpt() != "given" {
		t.Error("summary not preferred")
	}
}

func TestCreateWithChart(t *testing.T) {
	runContentBoundary(t, checkCreateWithChart)
}

func checkCreateWithChart(t *testing.T, f fixture) {
	chart := "```arto-chart\n" + `{"title":"Cache hit rate","data":{"values":[{"day":"2026-10-01","rate":91.5},{"day":"2026-10-02","rate":94}]},` +
		`"mark":"line","encoding":{"x":{"field":"day","type":"temporal"},"y":{"field":"rate","type":"quantitative","title":"Hit rate (%)"}}}` + "\n```\n"
	p := f.create(t, posts.CreateInput{Title: "Caching", BodyMarkdown: "The cache warmed up.\n\n" + chart})
	if !strings.Contains(p.BodyHTML, `<figure class="post-chart">`) || !strings.Contains(p.BodyHTML, `class="post-chart__line"`) {
		t.Errorf("html = %s", p.BodyHTML)
	}
	if want := "The cache warmed up. Cache hit rate day · Hit rate (%); 2026-10-01 · 91.5; 2026-10-02 · 94."; p.BodyText != want {
		t.Errorf("text = %q, want %q", p.BodyText, want)
	}
	if ex := p.Excerpt(); ex != "The cache warmed up." {
		t.Errorf("excerpt = %q", ex)
	}
	_, err := f.svc.Create(context.Background(), posts.CreateInput{Actor: f.act(f.owner), Persona: "alice",
		BodyMarkdown: strings.Replace(chart, `"rate":94`, `"rate":"94"`, 1)})
	var ve *posts.ValidationError
	if !errors.As(err, &ve) || ve.Field != "body_markdown" || !strings.Contains(ve.Message, "component 1 (arto-chart): data.values[1].rate: encoding.y is quantitative") {
		t.Errorf("err = %v", err)
	}
}
