package posts_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

// TestTeamReadRule checks the read rule (ADR 0042) on every read path: a
// member reads their own posts and the team's published team and link
// posts; drafts and private posts are the author's; other teams, removed
// and disabled members and, with teams off, other teams' posts get
// nothing. Author-only ops stay the author's; deletes are the author's or
// a team admin's.
func TestTeamReadRule(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, teamOptions(), checkTeamReadRule)
}

// TestUsingMedia: the artifacts shown as using an image follow the team read
// rule, so a teammate's private artifact or draft is never revealed.
func TestUsingMedia(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		const path = "/media/0123456789abcdef01234567.png"
		admin, ann, ben := env.Owner(t, "a", "Admin"), env.Owner(t, "ann", "Ann"), env.Owner(t, "ben", "Ben")
		team := env.SharedTeam(t, admin, "Xray", ann, ben).ID
		env.Persona(t, ann.ID, "ann", "Ann")
		env.Persona(t, ben.ID, "ben", "Ben")
		post := func(in posts.CreateInput) posts.Post {
			if in.Actor.TeamID == "" {
				in.Actor.TeamID = team
			}
			return env.Post(t, in)
		}
		mine, theirs := posts.Actor{UserID: ann.ID}, posts.Actor{UserID: ben.ID}
		embed := "![x](" + path + ")"
		body := post(posts.CreateInput{Actor: mine, Persona: "ann", BodyMarkdown: embed, Visibility: posts.VisibilityPrivate, Status: posts.StatusDraft})
		cover := post(posts.CreateInput{Actor: mine, Persona: "ann", CoverImageURL: path})
		html := post(posts.CreateInput{Actor: mine, Persona: "ann", Format: posts.FormatHTML, BodyMarkdown: "x",
			ArtifactHTML: `<!doctype html><html><head><title>x</title></head><body><img src="` + path + `" alt="x"></body></html>`})
		shared := post(posts.CreateInput{Actor: theirs, Persona: "ben", BodyMarkdown: embed, Visibility: posts.VisibilityTeam, Status: posts.StatusPublished})
		post(posts.CreateInput{Actor: mine, Persona: "ann", BodyMarkdown: "![x](/media/ffffffffffffffffffffffff.png)"})
		post(posts.CreateInput{Actor: theirs, Persona: "ben", BodyMarkdown: embed, Visibility: posts.VisibilityPrivate, Status: posts.StatusPublished})
		post(posts.CreateInput{Actor: theirs, Persona: "ben", BodyMarkdown: embed, Visibility: posts.VisibilityTeam, Status: posts.StatusDraft})
		post(posts.CreateInput{Actor: posts.Actor{UserID: ann.ID, TeamID: env.Team()}, Persona: "ann", BodyMarkdown: embed})

		for _, tc := range []struct {
			name  string
			actor posts.Actor
			want  []posts.Post
		}{
			{"member", posts.Actor{UserID: ann.ID, TeamID: team}, []posts.Post{body, cover, html, shared}},
			{"non-member", posts.Actor{UserID: admin.ID, TeamID: team}, nil},
		} {
			got, err := env.Posts.UsingMedia(t.Context(), tc.actor, path, 0)
			if err != nil {
				t.Fatal(err)
			}
			ids, want := postIDs(got.Posts), postIDs(tc.want)
			slices.Sort(ids)
			slices.Sort(want)
			if !slices.Equal(ids, want) || got.Total != len(want) {
				t.Errorf("%s: %v (total %d), want %v", tc.name, ids, got.Total, want)
			}
		}
		if got, err := env.Posts.UsingMedia(t.Context(), posts.Actor{UserID: ann.ID, TeamID: team}, path, 1); err != nil || len(got.Posts) != 1 || got.Total != 4 {
			t.Errorf("limited = %d of %d, %v; want 1 of 4", len(got.Posts), got.Total, err)
		}
	})
}

func checkTeamReadRule(t *testing.T, env *testkit.Env) {
	ctx := context.Background()
	svc := env.Posts
	a := env.Owner(t, "a", "Ann") // instance admin, installation team
	m := env.Owner(t, "m", "Mo")  // installation team member
	b := env.Owner(t, "b", "Bee") // author in X
	c := env.Owner(t, "c", "Cy")  // member of X
	d := env.Owner(t, "d", "Dee") // admin of X
	x := env.SharedTeam(t, a, "Xray", d, b, c).ID
	for u, h := range map[string]string{m.ID: "em", b.ID: "bee", c.ID: "cee"} {
		env.Persona(t, u, h, h)
	}
	inX := func(u identity.User) posts.Actor { return posts.Actor{UserID: u.ID, TeamID: x} }
	post := func(u identity.User, team string, handle string, v posts.Visibility, st posts.Status) posts.Post {
		return env.Post(t, posts.CreateInput{Actor: posts.Actor{UserID: u.ID, TeamID: team}, Persona: handle,
			Title: "kudu " + string(v) + " " + string(st), Visibility: v, Status: st})
	}
	bt := post(b, x, "bee", posts.VisibilityTeam, posts.StatusPublished)
	bl := post(b, x, "bee", posts.VisibilityLink, posts.StatusPublished)
	bp := post(b, x, "bee", posts.VisibilityPrivate, posts.StatusPublished)
	bd := post(b, x, "bee", posts.VisibilityTeam, posts.StatusDraft)
	mt := post(m, env.Team(), "em", posts.VisibilityTeam, posts.StatusPublished)
	ml := post(m, env.Team(), "em", posts.VisibilityLink, posts.StatusPublished)

	reads := func(s *posts.Service, u identity.User, p posts.Post) bool {
		t.Helper()
		got, err := s.GetReadable(ctx, u.ID, p.ID)
		if err != nil && !errors.Is(err, posts.ErrNotFound) {
			t.Fatalf("GetReadable(%s, %s) = %v", u.DisplayName, p.Title, err)
		}
		if err == nil && (got.AuthorName == "" || got.TeamID == "") {
			t.Errorf("GetReadable(%s, %s) author %q team %q", u.DisplayName, p.Title, got.AuthorName, got.TeamID)
		}
		return err == nil
	}
	// listed returns the posts actor lists under ScopeTeam on every list
	// path (Feed, Search, AdminList of published), checking they agree.
	listed := func(s *posts.Service, actor posts.Actor) []string {
		t.Helper()
		feed, err := s.Feed(ctx, posts.FeedQuery{Actor: actor, Scope: posts.ScopeTeam})
		if err != nil {
			t.Fatal(err)
		}
		hits, err := s.Search(ctx, posts.SearchQuery{Actor: actor, Scope: posts.ScopeTeam, Q: "kudu"})
		if err != nil {
			t.Fatal(err)
		}
		admin, err := s.AdminList(ctx, posts.AdminQuery{Actor: actor, Scope: posts.ScopeTeam, Status: "published"})
		if err != nil {
			t.Fatal(err)
		}
		st, err := s.Stats(ctx, actor, posts.ScopeTeam)
		if err != nil {
			t.Fatal(err)
		}
		ids := postIDs(feed.Posts)
		slices.Sort(ids)
		for name, other := range map[string][]string{"search": hitIDs(hits.Hits), "admin": postIDs(admin.Posts)} {
			slices.Sort(other)
			if !slices.Equal(other, ids) {
				t.Errorf("%s lists %v, feed %v", name, other, ids)
			}
		}
		if st.Published != len(ids) {
			t.Errorf("stats published = %d, feed %d", st.Published, len(ids))
		}
		return ids
	}
	sorted := func(ps ...posts.Post) []string {
		ids := postIDs(ps)
		slices.Sort(ids)
		return ids
	}

	// Allow: a member reads the team's published team and link posts.
	for _, p := range []posts.Post{bt, bl} {
		if !reads(svc, c, p) {
			t.Errorf("member cannot read %s", p.Title)
		}
	}
	if got := listed(svc, inX(c)); !slices.Equal(got, sorted(bt, bl)) {
		t.Errorf("member's team lists = %v, want team and link posts", got)
	}
	if got := listed(svc, inX(b)); !slices.Equal(got, sorted(bt, bl, bp)) {
		t.Errorf("author's team lists = %v, want own published posts", got)
	}

	// Deny: another team, a teammate's private post or draft.
	for _, tc := range []struct {
		name string
		u    identity.User
		p    posts.Post
	}{{"other team", a, bt}, {"other team link", a, bl}, {"teammate private", c, bp}, {"teammate draft", c, bd}} {
		if reads(svc, tc.u, tc.p) {
			t.Errorf("%s: read", tc.name)
		}
	}
	if got := listed(svc, posts.Actor{UserID: a.ID, TeamID: x}); len(got) != 0 {
		t.Errorf("non-member lists %v", got)
	}

	// Author-only ops: a teammate who can read the post cannot change it.
	notFound := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, posts.ErrNotFound) {
			t.Errorf("%s = %v, want ErrNotFound", name, err)
		}
	}
	_, err := svc.Get(ctx, inX(c), bt.ID)
	notFound("teammate Get", err)
	_, err = svc.Update(ctx, posts.UpdateInput{Actor: inX(c), ID: bt.ID, Title: ptr("hijacked")})
	notFound("teammate Update", err)
	_, err = svc.SetStatus(ctx, inX(c), bt.ID, posts.StatusDraft, "web")
	notFound("teammate SetStatus", err)
	_, err = svc.SetVisibility(ctx, inX(c), bt.ID, posts.VisibilityPrivate, "web")
	notFound("teammate SetVisibility", err)
	_, err = svc.Revisions(ctx, inX(c), bt.ID)
	notFound("teammate Revisions", err)
	_, err = svc.Get(ctx, posts.Actor{UserID: b.ID, TeamID: env.Team()}, bt.ID)
	notFound("author acting in another team", err)

	// A removed member loses even their own posts; rejoining restores them.
	if _, err := env.Identity.RemoveTeamMember(ctx, d.ID, x, b.ID, false); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Get(ctx, inX(b), bt.ID)
	notFound("removed author Get", err)
	if reads(svc, b, bt) {
		t.Error("removed author reads own post")
	}
	if !reads(svc, c, bt) {
		t.Error("member cannot read a removed author's team post")
	}
	env.JoinTeam(t, d, x, b)
	if _, err := svc.Get(ctx, inX(b), bt.ID); err != nil {
		t.Errorf("rejoined author Get = %v", err)
	}

	// A disabled reader reads nothing; a disabled author's team post stays
	// readable.
	if err := env.Identity.SetDisabled(ctx, a.ID, c.ID, true); err != nil {
		t.Fatal(err)
	}
	if reads(svc, c, bt) {
		t.Error("disabled member reads")
	}
	if err := env.Identity.SetDisabled(ctx, a.ID, c.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := env.Identity.SetDisabled(ctx, a.ID, b.ID, true); err != nil {
		t.Fatal(err)
	}
	if !reads(svc, c, bt) {
		t.Error("member cannot read a disabled author's team post")
	}
	if err := env.Identity.SetDisabled(ctx, a.ID, b.ID, false); err != nil {
		t.Fatal(err)
	}

	// Teams off: other teams are dormant, even to their authors; team reads
	// as private; a teammate's link post opens by URL but is listed nowhere.
	off := posts.NewService(env.DB, env.Search, posts.Options{Now: env.Clock.Now, PublicReads: true})
	_, err = off.Get(ctx, inX(b), bt.ID)
	notFound("teams off: dormant team Get", err)
	if reads(off, b, bt) {
		t.Error("teams off: author reads a dormant team's post")
	}
	if reads(off, a, mt) {
		t.Error("teams off: teammate reads a team post")
	}
	if !reads(off, m, mt) {
		t.Error("teams off: author cannot read own team post")
	}
	if !reads(off, a, ml) {
		t.Error("teams off: teammate cannot open a link post")
	}
	if got := listed(off, env.Actor(a.ID)); len(got) != 0 {
		t.Errorf("teams off: team scope lists %v, want own posts only (none)", got)
	}

	// Deletes: the author or an admin of the post's team.
	notFound("member Delete", svc.Delete(ctx, inX(c), bt.ID))
	if _, err := svc.PrivateCountByAuthor(ctx, inX(c), b.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("member PrivateCountByAuthor = %v", err)
	}
	if _, err := svc.DeletePrivateByAuthor(ctx, inX(c), b.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("member DeletePrivateByAuthor = %v", err)
	}
	if _, err := svc.PrivateCountByAuthor(ctx, posts.Actor{UserID: a.ID, TeamID: x}, b.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("instance admin outside X PrivateCountByAuthor = %v", err)
	}
	if n, err := svc.PrivateCountByAuthor(ctx, inX(d), b.ID); err != nil || n != 2 {
		t.Errorf("admin PrivateCountByAuthor = %d %v, want 2 (private and draft)", n, err)
	}
	if n, err := svc.DeletePrivateByAuthor(ctx, inX(d), b.ID); err != nil || n != 2 {
		t.Errorf("admin DeletePrivateByAuthor = %d %v, want 2", n, err)
	}
	if _, err := svc.Get(ctx, inX(b), bp.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("deleted private post Get = %v", err)
	}
	if !reads(svc, c, bt) {
		t.Error("team post gone after DeletePrivateByAuthor")
	}
	if err := svc.Delete(ctx, inX(d), bl.ID); err != nil {
		t.Errorf("admin Delete of a member's post = %v", err)
	}
	if err := svc.Delete(ctx, inX(b), bt.ID); err != nil {
		t.Errorf("author Delete = %v", err)
	}
}
