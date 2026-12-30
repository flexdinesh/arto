package posts_test

import (
	"errors"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestGroupAccess(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, teamOptions(), func(t *testing.T, e *testkit.Env) {
		ctx, s := t.Context(), e.Posts
		root, admin, ann, ben := e.Owner(t, "root", "Root"), e.Owner(t, "admin", "Admin"), e.Owner(t, "ann", "Ann"), e.Owner(t, "ben", "Ben")
		team := e.SharedTeam(t, root, "Groups", admin, ann, ben).ID
		a, b := posts.Actor{UserID: ann.ID, TeamID: team}, posts.Actor{UserID: ben.ID, TeamID: team}
		e.Persona(t, ann.ID, "ann", "Ann")
		e.Persona(t, ben.ID, "ben", "Ben")
		p := e.Post(t, posts.CreateInput{Actor: a, Persona: "ann", Title: "First", Visibility: posts.VisibilityPrivate})
		q := e.Post(t, posts.CreateInput{Actor: b, Persona: "ben", Title: "Second", Visibility: posts.VisibilityTeam})
		var g posts.Group
		change := func(in posts.GroupChange) posts.Group {
			t.Helper()
			if in.Actor.UserID == "" {
				in.Actor = a
			}
			if in.Action != "create" {
				in.ID, in.Version = g.ID, g.Version
			}
			got, err := s.ChangeGroup(ctx, in)
			if err != nil {
				t.Fatal(in.Action, err)
			}
			return got
		}
		for range 2 {
			g = change(posts.GroupChange{Action: "create", Kind: posts.Collection, Title: "Notes"})
			g = change(posts.GroupChange{Action: "add", PostID: p.ID})
		}
		g = change(posts.GroupChange{Action: "create", Kind: posts.Series, Title: "Parts"})
		g = change(posts.GroupChange{Action: "add", PostID: p.ID})
		denied := func(actor posts.Actor) {
			t.Helper()
			empty := actor.UserID == "" || actor.TeamID == ""
			if _, n, err := s.ListGroups(ctx, posts.GroupQuery{Actor: actor, Scope: posts.ScopeTeam}); n != 0 || (err != nil) != empty {
				t.Fatalf("list %v: %d, %v", actor, n, err)
			}
			_, read := s.Group(ctx, actor, g.ID, "")
			if refs, err := s.GroupsFor(ctx, actor, []string{p.ID}); len(refs) != 0 || (err != nil) != empty {
				t.Errorf("memberships %v: %v, %v", actor, refs, err)
			}
			_, edit := s.ChangeGroup(ctx, posts.GroupChange{Actor: actor, Action: "delete", ID: g.ID, Version: g.Version})
			for _, err := range []error{read, edit} {
				if err == nil || !empty && !errors.Is(err, posts.ErrNotFound) {
					t.Errorf("actor %v: %v", actor, err)
				}
			}
		}
		denied(b)
		denied(posts.Actor{TeamID: team})
		denied(posts.Actor{UserID: a.UserID})
		denied(posts.Actor{UserID: admin.ID, TeamID: team})
		if _, err := s.ChangeGroup(ctx, posts.GroupChange{Actor: a, ID: g.ID, Version: g.Version, Action: "access", Visibility: posts.VisibilityTeam}); err == nil {
			t.Fatal("shared private item")
		}
		g = change(posts.GroupChange{Action: "access", Visibility: posts.VisibilityTeam, ApplyToAll: true})
		if _, err := s.ReadableGroup(ctx, "", g.ID, ""); !errors.Is(err, posts.ErrNotFound) {
			t.Fatal("team leaked", err)
		}
		g = change(posts.GroupChange{Actor: b, Action: "add", PostID: q.ID})
		g = change(posts.GroupChange{Actor: b, Action: "move", PostID: q.ID, Position: 1})
		if g.Items[0].ID != q.ID || g.CanShare || g.CanDelete {
			t.Fatal("curation or order")
		}
		g = change(posts.GroupChange{Action: "move", PostID: p.ID, Position: 1})
		for _, who := range []posts.Actor{a, b} {
			if _, err := s.ChangeGroup(ctx, posts.GroupChange{Actor: who, ID: g.ID, Version: g.Version, Action: "access", Visibility: posts.VisibilityLink, ApplyToAll: true}); err == nil {
				t.Fatal("changed another author's access")
			}
		}
		if got, err := s.Get(ctx, a, p.ID); err != nil || got.Version != p.Version+1 || !got.IsTeam() {
			t.Fatal("partial change", err)
		}
		if _, err := s.SetVisibility(ctx, b, q.ID, posts.VisibilityPrivate, "web"); err != nil {
			t.Fatal(err)
		}
		hidden, err := s.Group(ctx, a, g.ID, "")
		if err != nil || len(hidden.Items) != 1 || hidden.Items[0].ID != p.ID {
			t.Fatal("private item remained visible", err)
		}
		tiles, n, err := s.ListGroups(ctx, posts.GroupQuery{Actor: a, Kind: posts.Series, Preview: true})
		if err != nil || n != 1 || len(tiles) != 1 || len(tiles[0].Items) != 1 || tiles[0].Items[0].Title != p.Title {
			t.Fatal("preview leaked hidden item", err)
		}
		g = change(posts.GroupChange{Action: "remove_unavailable"})
		if g.Count != 1 {
			t.Fatal("unavailable item retained")
		}
		g = change(posts.GroupChange{Action: "access", Visibility: posts.VisibilityLink, ApplyToAll: true})
		if pub, err := s.ReadableGroup(ctx, "", g.ID, ""); err != nil || pub.CanCurate || len(pub.Items) != 1 {
			t.Fatal("public", err)
		}
		denied(posts.Actor{UserID: a.UserID, TeamID: e.Team()})
		if _, err := e.Identity.RemoveTeamMember(ctx, admin.ID, team, b.UserID, false); err != nil {
			t.Fatal(err)
		}
		denied(b)
		if _, err := s.SetStatus(ctx, a, p.ID, posts.StatusDraft, "web"); err != nil {
			t.Fatal(err)
		}
		if pub, err := s.ReadableGroup(ctx, "", g.ID, ""); err != nil || len(pub.Items) != 0 || pub.Count != 0 {
			t.Fatal("draft leaked", err)
		}
		if _, err := s.ChangeGroup(ctx, posts.GroupChange{Actor: a, ID: g.ID, Version: g.Version, Action: "access", Visibility: posts.VisibilityTeam, ApplyToAll: true}); err == nil {
			t.Fatal("shared draft")
		}
		change(posts.GroupChange{Actor: posts.Actor{UserID: admin.ID, TeamID: team}, Action: "delete"})
		if got, err := s.Get(ctx, a, p.ID); err != nil || got.IsPublished() || !got.IsLink() {
			t.Fatal("delete affected draft", err)
		}
	})
}

// Part numbers follow what is left of a series, and its series leads an
// artifact's groups.
func TestGroupsFor(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, teamOptions(), func(t *testing.T, e *testkit.Env) {
		ctx := t.Context()
		a := posts.Actor{UserID: e.Owner(t, "ann", "Ann").ID, TeamID: e.Team()}
		e.Persona(t, a.UserID, "ann", "Ann")
		var ids []string
		for _, title := range []string{"One", "Two", "Three"} {
			ids = append(ids, e.Post(t, posts.CreateInput{Actor: a, Persona: "ann", Title: title}).ID)
		}
		for _, in := range []struct {
			kind  posts.GroupKind
			title string
			posts []string
		}{{posts.Series, "Parts", ids}, {posts.Collection, "Notes", ids[2:]}} {
			g, err := e.Posts.ChangeGroup(ctx, posts.GroupChange{Actor: a, Action: "create", Kind: in.kind, Title: in.title})
			for _, id := range in.posts {
				if err == nil {
					g, err = e.Posts.ChangeGroup(ctx, posts.GroupChange{Actor: a, Action: "add", ID: g.ID, Version: g.Version, PostID: id})
				}
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := e.Posts.Delete(ctx, a, ids[0]); err != nil {
			t.Fatal(err)
		}
		refs, err := e.Posts.GroupsFor(ctx, a, ids)
		if err != nil || len(refs) != 2 || len(refs[ids[1]]) != 1 || len(refs[ids[2]]) != 2 {
			t.Fatal(refs, err)
		}
		if one, two, notes := refs[ids[1]][0], refs[ids[2]][0], refs[ids[2]][1]; one.Part != 1 || two.Part != 2 || two.Total != 2 ||
			notes.Kind != posts.Collection || notes.Part != 0 || notes.Total != 1 {
			t.Fatal(refs)
		}
	})
}

// A group created with an artifact holds it, or is not created at all.
func TestGroupCreateWithArtifact(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, teamOptions(), func(t *testing.T, e *testkit.Env) {
		ctx := t.Context()
		a := posts.Actor{UserID: e.Owner(t, "ann", "Ann").ID, TeamID: e.Team()}
		e.Persona(t, a.UserID, "ann", "Ann")
		p := e.Post(t, posts.CreateInput{Actor: a, Persona: "ann", Title: "Part"})
		create := posts.GroupChange{Actor: a, Action: "create", Kind: posts.Series, Title: "100% done", PostID: p.ID}
		g, err := e.Posts.ChangeGroup(ctx, create)
		if err != nil || len(g.Items) != 1 || g.Items[0].ID != p.ID {
			t.Fatal(g, err)
		}
		// It is in a series already, and another one is not there to add.
		var invalid *posts.ValidationError
		if _, err := e.Posts.ChangeGroup(ctx, create); !errors.As(err, &invalid) {
			t.Fatal(err)
		}
		create.PostID = "missing"
		if _, err := e.Posts.ChangeGroup(ctx, create); !errors.Is(err, posts.ErrNotFound) {
			t.Fatal(err)
		}
		// The title filter takes wildcards as written.
		for q, want := range map[string]int{"": 1, "DONE": 1, "0%": 1, "1%d": 0, "_": 0, "\\": 0} {
			if _, n, err := e.Posts.ListGroups(ctx, posts.GroupQuery{Actor: a, Scope: posts.ScopeMine, Q: q}); n != want || err != nil {
				t.Errorf("groups titled %q: %d, %v", q, n, err)
			}
		}
	})
}

// Both engines must arbitrate simultaneous claims on one artifact.
func TestGroupSeriesRace(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, e *testkit.Env) {
		ctx := t.Context()
		a := posts.Actor{UserID: e.Owner(t, "ann", "Ann").ID, TeamID: e.Team()}
		e.Persona(t, a.UserID, "ann", "Ann")
		p := e.Post(t, posts.CreateInput{Actor: a, Persona: "ann", Title: "Part"})
		start, done := make(chan struct{}), make(chan error, 2)
		for range 2 {
			g, err := e.Posts.ChangeGroup(ctx, posts.GroupChange{Actor: a, Action: "create", Title: "Series", Kind: posts.Series})
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				<-start
				_, err := e.Posts.ChangeGroup(ctx, posts.GroupChange{Actor: a, Action: "add", ID: g.ID, Version: g.Version, PostID: p.ID})
				done <- err
			}()
		}
		close(start)
		wins := 0
		for range 2 {
			if err := <-done; err == nil {
				wins++
			} else if !errors.As(err, new(*posts.ValidationError)) {
				t.Error(err)
			}
		}
		if wins != 1 {
			t.Fatalf("winners: %d", wins)
		}
		refs, err := e.Posts.GroupsFor(ctx, a, []string{p.ID})
		if err != nil || len(refs[p.ID]) != 1 {
			t.Fatal(refs, err)
		}
		g, err := e.Posts.Group(ctx, a, refs[p.ID][0].ID, "")
		if err != nil || len(g.Items) != 1 {
			t.Fatal(err)
		}
		if _, err := e.Posts.ChangeGroup(ctx, posts.GroupChange{Actor: a, Action: "delete", ID: g.ID, Version: g.Version - 1}); !errors.Is(err, posts.ErrConflict) {
			t.Fatal("stale delete", err)
		}
	})
}
