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

// TestSetArchived: the author or an admin of the team archives a post they
// can read; it leaves every list for the whole team unless asked for, and
// nothing else about it changes (ADR 0065).
func TestSetArchived(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, teamOptions(), checkSetArchived)
}

func checkSetArchived(t *testing.T, env *testkit.Env) {
	ctx := context.Background()
	svc := env.Posts
	a := env.Owner(t, "a", "Ann") // instance admin, outside X
	b := env.Owner(t, "b", "Bee") // author in X
	c := env.Owner(t, "c", "Cy")  // member of X
	d := env.Owner(t, "d", "Dee") // admin of X
	x := env.SharedTeam(t, a, "Xray", d, b, c).ID
	env.Persona(t, b.ID, "bee", "Bee")
	inX := func(u identity.User) posts.Actor { return posts.Actor{UserID: u.ID, TeamID: x} }
	post := func(v posts.Visibility) posts.Post {
		return env.Post(t, posts.CreateInput{Actor: inX(b), Persona: "bee", Title: "kudu " + string(v), Visibility: v})
	}
	link, private, kept := post(posts.VisibilityLink), post(posts.VisibilityPrivate), post(posts.VisibilityTeam)

	for _, tc := range []struct {
		name string
		a    posts.Actor
		id   string
	}{
		{"teammate", inX(c), link.ID},
		{"outside the team", inX(a), link.ID},
		{"author acting in another team", env.Actor(b.ID), link.ID},
		{"team admin, private post", inX(d), private.ID},
		{"missing", inX(b), "nope"},
	} {
		if _, err := svc.SetArchived(ctx, tc.a, tc.id, true); !errors.Is(err, posts.ErrNotFound) {
			t.Errorf("%s = %v, want ErrNotFound", tc.name, err)
		}
	}

	env.Clock.Advance(1e9)
	got, err := svc.SetArchived(ctx, inX(d), link.ID, true) // a team admin
	if err != nil || !got.ArchivedAt.Equal(env.Clock.Now()) {
		t.Fatalf("team admin archive = %v %v", got.ArchivedAt, err)
	}
	first := got.ArchivedAt
	env.Clock.Advance(1e9)
	if got, err = svc.SetArchived(ctx, inX(b), link.ID, true); err != nil || !got.ArchivedAt.Equal(first) {
		t.Errorf("repeated archive = %v %v, want %v kept", got.ArchivedAt, err, first)
	}
	if got.Version != link.Version || !got.UpdatedAt.Equal(link.UpdatedAt) || got.Status != link.Status || got.Visibility != link.Visibility {
		t.Errorf("archiving changed the post: %+v", got)
	}

	// The whole team's lists leave it out; the filter finds it.
	for filter, want := range map[posts.Archived][]string{
		"":                    {kept.ID},
		posts.ArchivedInclude: {kept.ID, link.ID},
		posts.ArchivedOnly:    {link.ID},
	} {
		slices.Sort(want)
		hits, err := svc.Search(ctx, posts.SearchQuery{Actor: inX(c), Scope: posts.ScopeTeam, Q: "kudu", Archived: filter})
		if err != nil {
			t.Fatal(err)
		}
		listed, err := svc.ListMetadata(ctx, posts.AdminQuery{Actor: inX(c), Scope: posts.ScopeTeam, Archived: filter})
		if err != nil {
			t.Fatal(err)
		}
		for name, ids := range map[string][]string{"search": hitIDs(hits.Hits), "list": postIDs(listed.Posts)} {
			slices.Sort(ids)
			if !slices.Equal(ids, want) {
				t.Errorf("%s %q = %v, want %v", name, filter, ids, want)
			}
		}
	}
	feed, err := svc.Feed(ctx, posts.FeedQuery{Actor: inX(c), Scope: posts.ScopeTeam})
	if err != nil || !slices.Equal(postIDs(feed.Posts), []string{kept.ID}) {
		t.Errorf("feed = %v %v", postIDs(feed.Posts), err)
	}
	if st, err := svc.Stats(ctx, inX(c), posts.ScopeTeam); err != nil || st.Published != 1 {
		t.Errorf("stats = %+v %v, want 1 published", st, err)
	}
	_, err = svc.ListMetadata(ctx, posts.AdminQuery{Actor: inX(c), Archived: "maybe"})
	assertValidation(t, err, "archived")

	// It still opens, by its link too, and an edit leaves it archived.
	if _, err := svc.GetReadable(ctx, c.ID, link.ID); err != nil {
		t.Errorf("teammate opens an archived post: %v", err)
	}
	if _, err := svc.GetPublic(ctx, link.ID); err != nil {
		t.Errorf("shared link of an archived post: %v", err)
	}
	edited, err := svc.Update(ctx, posts.UpdateInput{Actor: inX(b), ID: link.ID, Title: ptr("kudu edited")})
	if err != nil || !edited.IsArchived() {
		t.Errorf("edited = archived %v, %v", edited.IsArchived(), err)
	}

	if got, err = svc.SetArchived(ctx, inX(b), link.ID, false); err != nil || got.IsArchived() {
		t.Fatalf("restore = %+v %v", got, err)
	}
	if st, err := svc.Stats(ctx, inX(c), posts.ScopeTeam); err != nil || st.Published != 2 {
		t.Errorf("stats after restore = %+v %v, want 2 published", st, err)
	}

	if _, err := env.Identity.RemoveTeamMember(ctx, d.ID, x, b.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetArchived(ctx, inX(b), link.ID, true); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("removed author = %v, want ErrNotFound", err)
	}
}
