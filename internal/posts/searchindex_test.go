package posts_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
)

// The posts.SearchIndex contract, run against every implementation: the
// FTS5 index on SQLite and the tsvector index on Postgres. Rank order is
// engine-specific, so no test compares it across engines.
func TestSearchIndexContract(t *testing.T) {
	for name, check := range map[string]func(*testing.T, fixture){
		"prefix":        checkIndexPrefix,
		"accents":       checkIndexAccents,
		"hyphens":       checkIndexHyphens,
		"actor":         checkIndexActor,
		"filters":       checkIndexFilters,
		"formats":       checkLibraryFormats,
		"snippets":      checkIndexSnippets,
		"paging":        checkIndexPaging,
		"no terms":      checkIndexNoTerms,
		"rank ordering": checkIndexRankOrdering,
	} {
		t.Run(name, func(t *testing.T) { runEngines(t, check) })
	}
	t.Run("team scope", func(t *testing.T) { runEnginesTeams(t, checkIndexTeamScope) })
}

// seqOf returns a post's seq, the reference an index returns.
func (f fixture) seqOf(t *testing.T, id string) int64 {
	t.Helper()
	var seq int64
	if err := f.db.Read.QueryRowContext(t.Context(), `SELECT seq FROM posts WHERE id = $1`, id).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	return seq
}

// indexSearch runs q on the fixture's index and returns the hits.
func (f fixture) indexSearch(t *testing.T, q posts.IndexQuery) []posts.IndexHit {
	t.Helper()
	if q.Actor == (posts.Actor{}) {
		q.Actor = f.act(f.owner)
	}
	hits, err := f.env.Search.Search(t.Context(), q)
	if err != nil {
		t.Fatalf("search %+v: %v", q, err)
	}
	return hits
}

// wantMatches checks that text matches exactly the given posts, in any order.
func (f fixture) wantMatches(t *testing.T, text string, want ...posts.Post) {
	t.Helper()
	var got, wantSeqs []int64
	for _, h := range f.indexSearch(t, posts.IndexQuery{Text: text}) {
		got = append(got, h.Seq)
	}
	for _, p := range want {
		wantSeqs = append(wantSeqs, f.seqOf(t, p.ID))
	}
	slices.Sort(got)
	slices.Sort(wantSeqs)
	if !slices.Equal(got, wantSeqs) {
		t.Errorf("text %q matched seqs %v, want %v", text, got, wantSeqs)
	}
}

func checkIndexPrefix(t *testing.T, f fixture) {
	kube := f.create(t, posts.CreateInput{Title: "Kubernetes operators", BodyMarkdown: "Reconcile loops."})
	both := f.create(t, posts.CreateInput{Title: "Operating notes", BodyMarkdown: "Kubectl tricks."})
	f.wantMatches(t, "kube", kube, both)
	f.wantMatches(t, "Kubernetes", kube)
	f.wantMatches(t, "recon", kube)
	f.wantMatches(t, "kube reconc", kube)
	f.wantMatches(t, "zzzunmatched")
	// Persona handle and name are searchable too.
	f.wantMatches(t, "alice", kube, both)
}

func checkIndexAccents(t *testing.T, f fixture) {
	cafe := f.create(t, posts.CreateInput{Title: "Café crème", BodyMarkdown: "Morning."})
	naive := f.create(t, posts.CreateInput{Title: "Naive bayes", BodyMarkdown: "Models."})
	f.wantMatches(t, "cafe", cafe)
	f.wantMatches(t, "CAFÉ", cafe)
	f.wantMatches(t, "creme", cafe)
	f.wantMatches(t, "naïve", naive)
}

func checkIndexHyphens(t *testing.T, f fixture) {
	release := f.create(t, posts.CreateInput{Title: "alice-2 release", BodyMarkdown: "A state-of-the-art build."})
	f.wantMatches(t, "2", release)
	f.wantMatches(t, "alice-2", release)
	f.wantMatches(t, "art", release)
	f.wantMatches(t, "state-of", release)
}

func checkIndexActor(t *testing.T, f fixture) {
	mine := f.create(t, posts.CreateInput{Title: "Shared wombat"})
	f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "Shared wombat", Visibility: posts.VisibilityPrivate})
	f.wantMatches(t, "wombat", mine)

	_, err := f.env.Search.Search(t.Context(), posts.IndexQuery{Actor: posts.Actor{TeamID: f.env.Team()}, Text: "wombat"})
	assertValidation(t, err, "user")
	_, err = f.env.Search.Search(t.Context(), posts.IndexQuery{Actor: posts.Actor{UserID: f.owner}, Text: "wombat"})
	assertValidation(t, err, "team")
}

// checkIndexTeamScope: with teams on, ScopeTeam finds the actor's own posts
// and the team's published team and link posts, never a teammate's private
// post or draft or another team's posts; ScopeMine finds only the actor's.
// With teams off only the installation team works and team scope is the
// actor's own posts. Hydration applies the same rule to whatever a buggy
// index returns.
func checkIndexTeamScope(t *testing.T, f fixture) {
	ctx := t.Context()
	owner, err := f.ids.User(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	crew := f.env.SharedTeam(t, owner, "Crew", owner)
	in := f.act(f.owner)
	mate := f.act(f.other)
	mine := f.create(t, posts.CreateInput{Title: "Okapi mine", Visibility: posts.VisibilityPrivate})
	myDraft := f.create(t, posts.CreateInput{Title: "Okapi my draft", Status: posts.StatusDraft})
	team := f.create(t, posts.CreateInput{Actor: mate, Persona: "carol", Title: "Okapi team", Visibility: posts.VisibilityTeam})
	link := f.create(t, posts.CreateInput{Actor: mate, Persona: "carol", Title: "Okapi link", Visibility: posts.VisibilityLink})
	f.create(t, posts.CreateInput{Actor: mate, Persona: "carol", Title: "Okapi private", Visibility: posts.VisibilityPrivate})
	f.create(t, posts.CreateInput{Actor: mate, Persona: "carol", Title: "Okapi draft", Visibility: posts.VisibilityTeam, Status: posts.StatusDraft})
	elsewhere := f.create(t, posts.CreateInput{Actor: posts.Actor{UserID: f.owner, TeamID: crew.ID}, Title: "Okapi crew", Visibility: posts.VisibilityTeam})

	seqs := func(ps ...posts.Post) []int64 {
		out := []int64{}
		for _, p := range ps {
			out = append(out, f.seqOf(t, p.ID))
		}
		slices.Sort(out)
		return out
	}
	found := func(q posts.IndexQuery) []int64 {
		t.Helper()
		q.Text = "okapi"
		hits, err := f.env.Search.Search(ctx, q)
		if err != nil {
			t.Fatalf("search %+v: %v", q, err)
		}
		out := []int64{}
		for _, h := range hits {
			out = append(out, h.Seq)
		}
		slices.Sort(out)
		return out
	}
	for _, tc := range []struct {
		name string
		q    posts.IndexQuery
		want []int64
	}{
		{"team", posts.IndexQuery{Actor: in, Scope: posts.ScopeTeam, Teams: true}, seqs(mine, myDraft, team, link)},
		{"mine", posts.IndexQuery{Actor: in, Scope: posts.ScopeMine, Teams: true}, seqs(mine, myDraft)},
		{"default scope", posts.IndexQuery{Actor: in, Teams: true}, seqs(mine, myDraft)},
		{"other team", posts.IndexQuery{Actor: posts.Actor{UserID: f.owner, TeamID: crew.ID}, Scope: posts.ScopeTeam, Teams: true}, seqs(elsewhere)},
		{"not a member", posts.IndexQuery{Actor: posts.Actor{UserID: f.other, TeamID: crew.ID}, Scope: posts.ScopeTeam, Teams: true}, seqs()},
		{"teams off: team scope is mine", posts.IndexQuery{Actor: in, Scope: posts.ScopeTeam}, seqs(mine, myDraft)},
		{"teams off: other team dormant", posts.IndexQuery{Actor: posts.Actor{UserID: f.owner, TeamID: crew.ID}, Scope: posts.ScopeTeam}, seqs()},
	} {
		if got := found(tc.q); !slices.Equal(got, tc.want) {
			t.Errorf("%s: seqs %v, want %v", tc.name, got, tc.want)
		}
	}

	buggy := posts.NewService(f.db, leakyIndex{SearchIndex: f.env.Search, db: f.db}, posts.Options{Now: f.clock.Now, PublicReads: true, Teams: true})
	res, err := buggy.Search(ctx, posts.SearchQuery{Actor: in, Scope: posts.ScopeTeam, Q: "anything"})
	if err != nil {
		t.Fatal(err)
	}
	got := hitIDs(res.Hits)
	slices.Sort(got)
	want := []string{mine.ID, team.ID, link.ID}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("buggy index team search = %v, want %v", got, want)
	}
}

func checkIndexFilters(t *testing.T, f fixture) {
	f.persona(t, f.owner, "bob", "Bob")
	published := f.create(t, posts.CreateInput{Title: "Quokka page"})
	draft := f.create(t, posts.CreateInput{Title: "Quokka draft", Status: posts.StatusDraft})
	slides := f.create(t, posts.CreateInput{Persona: "bob", Title: "Quokka deck", Format: posts.FormatSlides,
		BodyMarkdown: "# One\n\n---\n\n# Two"})
	f.create(t, posts.CreateInput{Title: "Unrelated"})
	archived := f.create(t, posts.CreateInput{Title: "Quokka archive", Format: posts.FormatMarkdown})
	if _, err := f.svc.SetArchived(t.Context(), f.act(f.owner), archived.ID, true); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		q    posts.IndexQuery
		want []posts.Post
	}{
		{"any", posts.IndexQuery{}, []posts.Post{published, draft, slides}},
		{"published", posts.IndexQuery{Status: posts.StatusPublished}, []posts.Post{published, slides}},
		{"draft", posts.IndexQuery{Status: posts.StatusDraft}, []posts.Post{draft}},
		{"slides", posts.IndexQuery{Format: posts.FormatSlides}, []posts.Post{slides}},
		{"multiple formats", posts.IndexQuery{Formats: []posts.Format{posts.FormatSlides, posts.FormatMarkdown}}, []posts.Post{slides}},
		{"page", posts.IndexQuery{Format: posts.FormatPage}, []posts.Post{published, draft}},
		{"persona", posts.IndexQuery{Persona: "bob"}, []posts.Post{slides}},
		{"persona and status", posts.IndexQuery{Persona: "alice", Status: posts.StatusDraft}, []posts.Post{draft}},
		{"unknown persona", posts.IndexQuery{Persona: "nobody"}, nil},
		{"with archived", posts.IndexQuery{Archived: posts.ArchivedInclude}, []posts.Post{published, draft, slides, archived}},
		{"only archived", posts.IndexQuery{Archived: posts.ArchivedOnly}, []posts.Post{archived}},
	}
	for _, tc := range cases {
		tc.q.Text = "quokka"
		var got, want []int64
		for _, h := range f.indexSearch(t, tc.q) {
			got = append(got, h.Seq)
		}
		for _, p := range tc.want {
			want = append(want, f.seqOf(t, p.ID))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: seqs %v, want %v", tc.name, got, want)
		}
	}
}

func checkLibraryFormats(t *testing.T, f fixture) {
	deck := f.create(t, posts.CreateInput{Title: "Quokka deck", Format: posts.FormatSlides, BodyMarkdown: "# One\n\n---\n\n# Two"})
	doc := f.create(t, posts.CreateInput{Title: "Quokka notes", Format: posts.FormatMarkdown})
	other := f.create(t, posts.CreateInput{Title: "Unrelated", Format: posts.FormatMarkdown})
	f.create(t, posts.CreateInput{Title: "Quokka page"})
	f.create(t, posts.CreateInput{Title: "Quokka draft", Format: posts.FormatMarkdown, Status: posts.StatusDraft})
	f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "Quokka private", Format: posts.FormatMarkdown})

	q := posts.AdminQuery{Actor: f.act(f.owner), Sort: "title", Status: "published",
		Formats: []posts.Format{posts.FormatSlides, posts.FormatMarkdown, posts.FormatSlides}}
	check := func(total int, want ...string) {
		t.Helper()
		page, err := f.svc.ListMetadata(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		if got := postIDs(page.Posts); page.Total != total || !slices.Equal(got, want) {
			t.Errorf("filter %+v: got %v of %d, want %v of %d", q, got, page.Total, want, total)
		}
	}
	check(3, deck.ID, doc.ID, other.ID)
	q.Q = "quokka"
	check(2, deck.ID, doc.ID)
	q.Limit, q.Offset = 1, 1
	check(2, doc.ID)

	for _, invalid := range []posts.Format{"", "unknown"} {
		q.Formats = []posts.Format{posts.FormatPage, invalid}
		_, err := f.svc.AdminList(t.Context(), q)
		assertValidation(t, err, "format")
	}
	q.Format, q.Formats = "page", []posts.Format{posts.FormatSlides}
	_, err := f.svc.AdminList(t.Context(), q)
	assertValidation(t, err, "format")
}

func checkIndexSnippets(t *testing.T, f fixture) {
	// The body holds literal sentinels and a literal <mark> tag: neither may
	// become highlighting. On SQLite this needs the per-search nonce.
	f.create(t, posts.CreateInput{Title: "Snip", BodyMarkdown: "Find the needle \x02here\x03 and `<mark>fake</mark>` & more."})
	hits := f.indexSearch(t, posts.IndexQuery{Text: "needle", Snippets: true})
	if len(hits) != 1 {
		t.Fatalf("hits = %+v", hits)
	}
	snip := hits[0].Snippet
	if strings.Count(snip, "<mark>") != 1 || strings.Count(snip, "</mark>") != 1 || !strings.Contains(snip, "<mark>needle</mark>") {
		t.Errorf("snippet marks = %q", snip)
	}
	// The literal tag is escaped (FTS5) or dropped as markup (ts_headline);
	// either way no raw markup is left besides the one real mark.
	bare := strings.NewReplacer("<mark>needle</mark>", "").Replace(snip)
	if strings.ContainsAny(bare, "<>\x02\x03") || !strings.Contains(snip, "&amp;") || !strings.Contains(snip, "fake") {
		t.Errorf("snippet escaping = %q", snip)
	}
	if hits := f.indexSearch(t, posts.IndexQuery{Text: "needle"}); len(hits) != 1 || hits[0].Snippet != "" {
		t.Errorf("snippet without Snippets = %+v", hits)
	}
}

func checkIndexPaging(t *testing.T, f fixture) {
	var all []int64
	for i := range 7 {
		p := f.create(t, posts.CreateInput{Title: fmt.Sprintf("Narwhal %d", i)})
		all = append(all, f.seqOf(t, p.ID))
		f.clock.Advance(time.Second)
	}
	slices.Sort(all)
	seqs := func(hits []posts.IndexHit) []int64 {
		var out []int64
		for _, h := range hits {
			out = append(out, h.Seq)
		}
		return out
	}
	var paged []int64
	for offset := 0; offset < 9; offset += 3 {
		page := seqs(f.indexSearch(t, posts.IndexQuery{Text: "narwhal", Limit: 3, Offset: offset}))
		if want := min(3, max(0, 7-offset)); len(page) != want {
			t.Errorf("offset %d: %d hits, want %d", offset, len(page), want)
		}
		paged = append(paged, page...)
	}
	unique := slices.Clone(paged)
	slices.Sort(unique)
	if !slices.Equal(unique, all) || len(paged) != len(all) {
		t.Errorf("pages %v, want each of %v once", paged, all)
	}
	everything := seqs(f.indexSearch(t, posts.IndexQuery{Text: "narwhal"}))
	if !slices.Equal(everything, paged) {
		t.Errorf("unlimited %v, want the pages' order %v", everything, paged)
	}
	if rest := seqs(f.indexSearch(t, posts.IndexQuery{Text: "narwhal", Offset: 2})); !slices.Equal(rest, paged[2:]) {
		t.Errorf("offset without limit %v, want %v", rest, paged[2:])
	}
}

func checkIndexNoTerms(t *testing.T, f fixture) {
	f.create(t, posts.CreateInput{Title: "Anything"})
	for _, text := range []string{"", "   ", "* - :", `"" ()`, "́"} {
		if hits := f.indexSearch(t, posts.IndexQuery{Text: text}); len(hits) != 0 {
			t.Errorf("text %q: hits %+v", text, hits)
		}
	}
	// Index syntax is neutralized, not interpreted.
	for _, text := range []string{`"anything" OR x`, "NEAR(anything", "anything:*", "anything & !x"} {
		f.indexSearch(t, posts.IndexQuery{Text: text})
	}
}

func checkIndexRankOrdering(t *testing.T, f fixture) {
	f.create(t, posts.CreateInput{Title: "Ibex", BodyMarkdown: "Mountain goats."})
	f.create(t, posts.CreateInput{Title: "Goats", BodyMarkdown: "An ibex climbs."})
	f.create(t, posts.CreateInput{Title: "Climbing", BodyMarkdown: "Ibex ibex ibex on cliffs."})
	hits := f.indexSearch(t, posts.IndexQuery{Text: "ibex"})
	if len(hits) != 3 {
		t.Fatalf("hits = %+v", hits)
	}
	for i := 1; i < len(hits); i++ {
		if hits[i].Rank > hits[i-1].Rank {
			t.Errorf("rank rises at %d: %+v", i, hits)
		}
	}
}

// leakyIndex is a broken SearchIndex: whatever the query, it returns every
// post in the database. Service must still return only what the owner may see.
type leakyIndex struct {
	posts.SearchIndex
	db *store.DB
}

func (x leakyIndex) Search(ctx context.Context, _ posts.IndexQuery) ([]posts.IndexHit, error) {
	rows, err := x.db.Read.QueryContext(ctx, `SELECT seq FROM posts ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []posts.IndexHit
	for rows.Next() {
		var h posts.IndexHit
		if err := rows.Scan(&h.Seq); err != nil {
			return nil, err
		}
		h.Snippet = "leaked"
		hits = append(hits, h, h) // duplicates too
	}
	return hits, rows.Err()
}

// Service hydrates index hits with owner-scoped SQL, so a buggy index cannot
// leak another owner's posts, or drafts into Search.
func TestSearchHydrationScopesBuggyIndex(t *testing.T) {
	runEngines(t, checkSearchHydrationScopesBuggyIndex)
}

func checkSearchHydrationScopesBuggyIndex(t *testing.T, f fixture) {
	ctx := t.Context()
	svc := posts.NewService(f.db, leakyIndex{SearchIndex: f.env.Search, db: f.db}, posts.Options{Now: f.clock.Now})
	mine := f.create(t, posts.CreateInput{Title: "Mine"})
	draft := f.create(t, posts.CreateInput{Title: "My draft", Status: posts.StatusDraft})
	f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "Theirs"})
	f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "Their draft", Status: posts.StatusDraft})

	res, err := svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "anything"})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(res.Hits); !slices.Equal(got, []string{mine.ID}) {
		t.Errorf("search hits = %v, want only %s", got, mine.ID)
	}
	page, err := svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Q: "anything", Sort: "title"})
	if err != nil {
		t.Fatal(err)
	}
	if got := postIDs(page.Posts); !slices.Equal(got, []string{mine.ID, draft.ID}) || page.Total != 2 {
		t.Errorf("admin list = %v total %d, want [%s %s] total 2", got, page.Total, mine.ID, draft.ID)
	}
	other, err := svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.other), Q: "anything"})
	if err != nil || len(other.Hits) != 1 || other.Hits[0].AuthorID != f.other {
		t.Errorf("other's search = %+v %v", other.Hits, err)
	}
	_, err = svc.Search(ctx, posts.SearchQuery{Q: "anything"})
	assertValidation(t, err, "user")
}

// AdminList's text filter finds every match in the index, then filters,
// sorts, counts and pages them like any other list.
func TestAdminListSearch(t *testing.T) {
	runDeployed(t, checkAdminListSearch)
}

func checkAdminListSearch(t *testing.T, f fixture) {
	ctx := t.Context()
	f.persona(t, f.owner, "bob", "Bob")
	var zebras []posts.Post
	for i := range 5 {
		in := posts.CreateInput{Title: fmt.Sprintf("Zebra %d", i), Visibility: posts.VisibilityPrivate}
		if i == 1 {
			in.Status = posts.StatusDraft
		}
		if i == 3 {
			in.Persona, in.Visibility = "bob", posts.VisibilityLink
		}
		zebras = append(zebras, f.create(t, in))
		f.clock.Advance(time.Second)
	}
	plain := f.create(t, posts.CreateInput{Title: "Plain"})
	f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "Zebra theirs"})
	ids := func(ps ...posts.Post) []string {
		var out []string
		for _, p := range ps {
			out = append(out, p.ID)
		}
		return out
	}
	z := zebras
	cases := []struct {
		q     posts.AdminQuery
		want  []string
		total int
	}{
		{posts.AdminQuery{Q: "zeb", Sort: "title"}, ids(z...), 5},
		{posts.AdminQuery{Q: "zeb", Sort: "title", Limit: 2}, ids(z[0], z[1]), 5},
		{posts.AdminQuery{Q: "zeb", Sort: "title", Limit: 2, Offset: 2}, ids(z[2], z[3]), 5},
		{posts.AdminQuery{Q: "zeb", Sort: "title", Limit: 2, Offset: 4}, ids(z[4]), 5},
		{posts.AdminQuery{Q: "zeb", Sort: "title", Limit: 2, Offset: 6}, nil, 5},
		{posts.AdminQuery{Q: "zeb", Sort: "created"}, ids(z[4], z[3], z[2], z[1], z[0]), 5},
		{posts.AdminQuery{Q: "zeb", Status: "draft"}, ids(z[1]), 1},
		{posts.AdminQuery{Q: "zeb", Persona: "bob"}, ids(z[3]), 1},
		{posts.AdminQuery{Q: "zeb", Visibility: "link"}, ids(z[3]), 1},
		{posts.AdminQuery{Q: "zeb", Format: "slides"}, nil, 0},
		{posts.AdminQuery{Q: "nomatch"}, nil, 0},
		// Text without a term filters nothing.
		{posts.AdminQuery{Q: "* - :", Sort: "title"}, ids(plain, z[0], z[1], z[2], z[3], z[4]), 6},
	}
	for _, tc := range cases {
		tc.q.Actor = f.act(f.owner)
		page, err := f.svc.AdminList(ctx, tc.q)
		if err != nil {
			t.Fatalf("%+v: %v", tc.q, err)
		}
		if got := postIDs(page.Posts); !slices.Equal(got, tc.want) || page.Total != tc.total {
			t.Errorf("%+v: got %v total %d, want %v total %d", tc.q, got, page.Total, tc.want, tc.total)
		}
	}
	_, err := f.svc.AdminList(ctx, posts.AdminQuery{Q: "zeb"})
	assertValidation(t, err, "user")
}
