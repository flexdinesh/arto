package posts_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

// TestVisibilityByMode checks the one visibility rule: private always, link
// with public reads (deployed), team with teams on; with no override new
// posts get the team's default (private).
func TestVisibilityByMode(t *testing.T) {
	t.Parallel()
	private, team, link := posts.VisibilityPrivate, posts.VisibilityTeam, posts.VisibilityLink
	modes := []struct {
		name     string
		each     func(*testing.T, testkit.Options, func(*testing.T, *testkit.Env))
		opts     testkit.Options
		all      []posts.Visibility
		settable []posts.Visibility
	}{
		{"local", testkit.EachWith, fixtureOptions(), []posts.Visibility{private}, []posts.Visibility{private}},
		{"deployed", testkit.EachDeployedWith, fixtureOptions(), []posts.Visibility{private, link}, []posts.Visibility{private, link}},
		{"teams", testkit.EachDeployedWith, teamOptions(), []posts.Visibility{private, team, link}, []posts.Visibility{private, team, link}},
	}
	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			m.each(t, m.opts, func(t *testing.T, env *testkit.Env) {
				f := newEnvFixture(t, env)
				ctx := context.Background()
				if got := f.svc.Visibilities(); !slices.Equal(got, m.all) {
					t.Errorf("Visibilities = %v, want %v", got, m.all)
				}
				if got := f.svc.SettableVisibilities(); !slices.Equal(got, m.settable) {
					t.Errorf("SettableVisibilities = %v, want %v", got, m.settable)
				}
				if v, err := f.svc.DefaultVisibility(ctx, f.act(f.owner)); err != nil || v != private {
					t.Errorf("DefaultVisibility with no override = %q, %v; want private", v, err)
				}
				if p := f.create(t, posts.CreateInput{Title: "default"}); p.Visibility != private {
					t.Errorf("new post with no override = %q, want private", p.Visibility)
				}
				want := "visibility: " + posts.VisibilityMessage(m.settable)
				for _, v := range []posts.Visibility{private, team, link, "unlisted", "public"} {
					_, err := f.svc.Create(ctx, posts.CreateInput{Actor: f.act(f.owner), Persona: "alice", Title: "Fixture artifact", BodyMarkdown: "x", Visibility: v})
					if slices.Contains(m.settable, v) {
						if err != nil {
							t.Errorf("create %q = %v", v, err)
						}
						continue
					}
					assertValidation(t, err, "visibility")
					if err.Error() != want {
						t.Errorf("create %q err = %q, want %q", v, err, want)
					}
				}
				err := f.svc.SetVisibilityOverride(ctx, f.act(f.owner), link)
				if slices.Contains(m.settable, link) {
					if err != nil {
						t.Errorf("SetVisibilityOverride(link) = %v", err)
					}
				} else {
					assertValidation(t, err, "visibility")
				}
				for _, v := range []posts.Visibility{link, team} {
					_, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Visibility: string(v)})
					if slices.Contains(m.all, v) {
						if err != nil {
							t.Errorf("AdminList %q = %v", v, err)
						}
						continue
					}
					assertValidation(t, err, "visibility")
				}
			})
		})
	}
}

func TestCreateVisibility(t *testing.T) {
	runDeployed(t, checkCreateVisibility)
}

func checkCreateVisibility(t *testing.T, f fixture) {
	ctx := context.Background()

	if err := f.svc.SetVisibilityOverride(ctx, f.act(f.owner), posts.VisibilityLink); err != nil {
		t.Fatal(err)
	}
	if p := f.create(t, posts.CreateInput{Title: "override link"}); p.Visibility != posts.VisibilityLink || !p.IsLink() {
		t.Errorf("with link override = %q, want link", p.Visibility)
	}
	// An explicit value beats the override either way.
	if p := f.create(t, posts.CreateInput{Title: "explicit private", Visibility: posts.VisibilityPrivate}); p.Visibility != posts.VisibilityPrivate {
		t.Errorf("explicit private = %q", p.Visibility)
	}
	if err := f.svc.SetVisibilityOverride(ctx, f.act(f.owner), posts.VisibilityPrivate); err != nil {
		t.Fatal(err)
	}
	if p := f.create(t, posts.CreateInput{Title: "override private"}); p.Visibility != posts.VisibilityPrivate || p.IsLink() {
		t.Errorf("with private override = %q, want private", p.Visibility)
	}
	if p := f.create(t, posts.CreateInput{Title: "explicit link", Visibility: posts.VisibilityLink}); p.Visibility != posts.VisibilityLink {
		t.Errorf("explicit link = %q", p.Visibility)
	}

	// The first revision records the visibility.
	p := f.create(t, posts.CreateInput{Title: "rev", Visibility: posts.VisibilityPrivate})
	revs, err := f.svc.Revisions(ctx, f.act(f.owner), p.ID)
	if err != nil || len(revs) != 1 || revs[0].Visibility != posts.VisibilityPrivate {
		t.Errorf("create revisions = %+v, %v", revs, err)
	}

	// The old value "public" is gone, not an alias (ADR 0027).
	public := posts.Visibility("public")
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: 1, Visibility: &public})
	assertVisibilityRejected(t, f, err)
}

// assertVisibilityRejected checks err is the visibility validation error
// naming the values f's service lets callers set.
func assertVisibilityRejected(t *testing.T, f fixture, err error) {
	t.Helper()
	assertValidation(t, err, "visibility")
	if want := "visibility: " + posts.VisibilityMessage(f.svc.SettableVisibilities()); err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}
}

func TestPreferences(t *testing.T) {
	runDeployed(t, checkPreferences)
}

func checkPreferences(t *testing.T, f fixture) {
	ctx := context.Background()

	for _, owner := range []string{f.owner, f.other} {
		if v, err := f.svc.DefaultVisibility(ctx, f.act(owner)); err != nil || v != posts.VisibilityPrivate {
			t.Fatalf("DefaultVisibility with no override = %q, %v; want private", v, err)
		}
	}
	if err := f.svc.SetVisibilityOverride(ctx, f.act(f.owner), posts.VisibilityLink); err != nil {
		t.Fatal(err)
	}
	if v, err := f.svc.DefaultVisibility(ctx, f.act(f.owner)); err != nil || v != posts.VisibilityLink {
		t.Errorf("owner after link = %q, %v; want link", v, err)
	}
	// One owner's override does not touch another's.
	if v, err := f.svc.DefaultVisibility(ctx, f.act(f.other)); err != nil || v != posts.VisibilityPrivate {
		t.Errorf("other after owner's change = %q, %v; want private", v, err)
	}
	if p := f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol"}); p.Visibility != posts.VisibilityPrivate {
		t.Errorf("other's new post = %q, want private", p.Visibility)
	}
	// Setting it again (upsert) works both ways.
	if err := f.svc.SetVisibilityOverride(ctx, f.act(f.owner), posts.VisibilityPrivate); err != nil {
		t.Fatal(err)
	}
	if v, err := f.svc.DefaultVisibility(ctx, f.act(f.owner)); err != nil || v != posts.VisibilityPrivate {
		t.Errorf("owner after private = %q, %v; want private", v, err)
	}
	if err := f.svc.SetVisibilityOverride(ctx, f.act(f.owner), posts.VisibilityLink); err != nil {
		t.Fatal(err)
	}
	if v, err := f.svc.DefaultVisibility(ctx, f.act(f.owner)); err != nil || v != posts.VisibilityLink {
		t.Errorf("owner after link again = %q, %v; want link", v, err)
	}
	assertVisibilityRejected(t, f, f.svc.SetVisibilityOverride(ctx, f.act(f.owner), posts.VisibilityTeam))

	if v, ok, err := f.svc.VisibilityOverride(ctx, f.act(f.owner)); err != nil || !ok || v != posts.VisibilityLink {
		t.Errorf("VisibilityOverride = %q %v %v; want link", v, ok, err)
	}
	if _, ok, err := f.svc.VisibilityOverride(ctx, f.act(f.other)); err != nil || ok {
		t.Errorf("other's VisibilityOverride = %v %v; want none", ok, err)
	}

	// Without an override the team's default applies, while it is settable.
	if _, err := f.db.Write.ExecContext(ctx, `UPDATE teams SET default_visibility = 'team' WHERE id = $1`, f.env.Team()); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ClearVisibilityOverride(ctx, f.act(f.owner)); err != nil {
		t.Fatal(err)
	}
	if v, err := f.svc.DefaultVisibility(ctx, f.act(f.owner)); err != nil || v != posts.VisibilityPrivate {
		t.Errorf("team default team with teams off = %q, %v; want private", v, err)
	}
	teams := posts.NewService(f.db, f.env.Search, posts.Options{Now: f.clock.Now, PublicReads: true, Teams: true})
	if v, err := teams.DefaultVisibility(ctx, f.act(f.owner)); err != nil || v != posts.VisibilityTeam {
		t.Errorf("team default with teams on = %q, %v; want team", v, err)
	}
	if err := teams.SetVisibilityOverride(ctx, f.act(f.owner), posts.VisibilityLink); err != nil {
		t.Fatal(err)
	}
	if v, err := teams.DefaultVisibility(ctx, f.act(f.owner)); err != nil || v != posts.VisibilityLink {
		t.Errorf("override over team default = %q, %v; want link", v, err)
	}
	if err := teams.ClearVisibilityOverride(ctx, f.act(f.owner)); err != nil {
		t.Fatal(err)
	}
	if v, err := teams.DefaultVisibility(ctx, f.act(f.owner)); err != nil || v != posts.VisibilityTeam {
		t.Errorf("after clear = %q, %v; want team", v, err)
	}

	// A team the user is not in answers nothing.
	stranger := posts.Actor{UserID: f.owner, TeamID: "no-such-team"}
	if _, err := f.svc.DefaultVisibility(ctx, stranger); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("non-member DefaultVisibility = %v", err)
	}
	if _, _, err := f.svc.VisibilityOverride(ctx, stranger); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("non-member VisibilityOverride = %v", err)
	}
	if err := f.svc.SetVisibilityOverride(ctx, stranger, posts.VisibilityLink); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("non-member SetVisibilityOverride = %v", err)
	}
	if err := f.svc.ClearVisibilityOverride(ctx, stranger); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("non-member ClearVisibilityOverride = %v", err)
	}

	for field, a := range map[string]posts.Actor{"user": {TeamID: f.env.Team()}, "team": {UserID: f.owner}} {
		_, err := f.svc.DefaultVisibility(ctx, a)
		assertValidation(t, err, field)
		_, _, err = f.svc.VisibilityOverride(ctx, a)
		assertValidation(t, err, field)
		assertValidation(t, f.svc.SetVisibilityOverride(ctx, a, posts.VisibilityLink), field)
		assertValidation(t, f.svc.ClearVisibilityOverride(ctx, a), field)
	}
}

func TestSetVisibility(t *testing.T) {
	runDeployed(t, checkSetVisibility)
}

func checkSetVisibility(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{Title: "toggle", Visibility: posts.VisibilityLink})
	f.clock.Advance(time.Hour)

	got, err := f.svc.SetVisibility(ctx, f.act(f.owner), p.ID, posts.VisibilityPrivate, "pat:laptop")
	if err != nil {
		t.Fatal(err)
	}
	if got.Visibility != posts.VisibilityPrivate || got.Version != 2 || !got.UpdatedAt.After(p.UpdatedAt) {
		t.Errorf("after SetVisibility = %q v%d updated %v", got.Visibility, got.Version, got.UpdatedAt)
	}
	if !got.PublishedAt.Equal(p.PublishedAt) || got.Status != p.Status {
		t.Errorf("SetVisibility changed status/published: %v %v", got.Status, got.PublishedAt)
	}
	rev, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Visibility != posts.VisibilityPrivate || rev.Via != "pat:laptop" || rev.EditNote != "visibility: private" {
		t.Errorf("revision = %+v", rev)
	}

	// Setting the current visibility is a no-op.
	same, err := f.svc.SetVisibility(ctx, f.act(f.owner), p.ID, posts.VisibilityPrivate, "web")
	if err != nil || same.Version != 2 {
		t.Errorf("no-op SetVisibility = v%d, %v", same.Version, err)
	}
	if revs, _ := f.svc.Revisions(ctx, f.act(f.owner), p.ID); len(revs) != 2 {
		t.Errorf("revisions after no-op = %d, want 2", len(revs))
	}

	back, err := f.svc.SetVisibility(ctx, f.act(f.owner), p.ID, posts.VisibilityLink, "web")
	if err != nil || back.Visibility != posts.VisibilityLink || back.Version != 3 {
		t.Errorf("back to link = %q v%d, %v", back.Visibility, back.Version, err)
	}

	_, err = f.svc.SetVisibility(ctx, f.act(f.owner), p.ID, "secret", "web")
	assertValidation(t, err, "visibility")
	_, err = f.svc.SetVisibility(ctx, f.act(f.owner), p.ID, "public", "web")
	assertVisibilityRejected(t, f, err)
	_, err = f.svc.SetVisibility(ctx, posts.Actor{}, p.ID, posts.VisibilityPrivate, "web")
	assertValidation(t, err, "user")
	if _, err := f.svc.SetVisibility(ctx, f.act(f.owner), "missing", posts.VisibilityPrivate, "web"); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("missing post = %v, want ErrNotFound", err)
	}

	// Another owner cannot change it.
	if _, err := f.svc.SetVisibility(ctx, f.act(f.other), p.ID, posts.VisibilityPrivate, "web"); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("other owner = %v, want ErrNotFound", err)
	}
	if cur, err := f.svc.Get(ctx, f.act(f.owner), p.ID); err != nil || cur.Visibility != posts.VisibilityLink || cur.Version != 3 {
		t.Errorf("post after other's attempt = %q v%d, %v", cur.Visibility, cur.Version, err)
	}
}

func TestGetPublic(t *testing.T) {
	runDeployed(t, checkGetPublic)
}

func checkGetPublic(t *testing.T, f fixture) {
	ctx := context.Background()
	linked := f.create(t, posts.CreateInput{Title: "link", Visibility: posts.VisibilityLink})
	private := f.create(t, posts.CreateInput{Title: "private", Visibility: posts.VisibilityPrivate})
	draft := f.create(t, posts.CreateInput{Title: "draft", Status: posts.StatusDraft, Visibility: posts.VisibilityLink})
	theirs := f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "theirs", Visibility: posts.VisibilityLink})

	got, err := f.svc.GetPublic(ctx, linked.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != linked.ID || got.Title != "link" || got.Persona.Handle != "alice" {
		t.Errorf("GetPublic = %+v", got)
	}
	// Not scoped to an owner: any link post resolves.
	if got, err := f.svc.GetPublic(ctx, theirs.ID); err != nil || got.ID != theirs.ID {
		t.Errorf("other owner's link post = %+v, %v", got, err)
	}

	notFound := func(name, id string) {
		t.Helper()
		if _, err := f.svc.GetPublic(ctx, id); !errors.Is(err, posts.ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
	notFound("private", private.ID)
	notFound("link draft", draft.ID)
	notFound("missing", "zzzzzzzzzzzz")
	notFound("empty id", "")

	// Visibility and status changes take effect at once.
	if _, err := f.svc.SetVisibility(ctx, f.act(f.owner), linked.ID, posts.VisibilityPrivate, "web"); err != nil {
		t.Fatal(err)
	}
	notFound("made private", linked.ID)
	if _, err := f.svc.SetStatus(ctx, f.act(f.owner), draft.ID, posts.StatusPublished, "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetPublic(ctx, draft.ID); err != nil {
		t.Errorf("published link draft = %v", err)
	}
	if _, err := f.svc.SetStatus(ctx, f.act(f.owner), draft.ID, posts.StatusDraft, "web"); err != nil {
		t.Fatal(err)
	}
	notFound("unpublished", draft.ID)

	// A disabled owner's link posts disappear, and return when re-enabled.
	if err := f.ids.SetDisabled(ctx, f.owner, f.other, true); err != nil {
		t.Fatal(err)
	}
	notFound("disabled owner", theirs.ID)
	if err := f.ids.SetDisabled(ctx, f.owner, f.other, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetPublic(ctx, theirs.ID); err != nil {
		t.Errorf("re-enabled owner = %v", err)
	}
}

func TestAdminListVisibility(t *testing.T) {
	runDeployed(t, checkAdminListVisibility)
}

func checkAdminListVisibility(t *testing.T, f fixture) {
	ctx := context.Background()
	pub := f.create(t, posts.CreateInput{Title: "pub", Visibility: posts.VisibilityLink})
	priv := f.create(t, posts.CreateInput{Title: "priv", Visibility: posts.VisibilityPrivate})
	f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "their pub", Visibility: posts.VisibilityLink})
	f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "their priv", Visibility: posts.VisibilityPrivate})

	ids := func(vis string) ([]string, int) {
		t.Helper()
		page, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Visibility: vis})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range page.Posts {
			out = append(out, p.ID)
		}
		return out, page.Total
	}
	if got, n := ids("link"); !slices.Equal(got, []string{pub.ID}) || n != 1 {
		t.Errorf("link = %v (%d), want [%s]", got, n, pub.ID)
	}
	if got, n := ids("private"); !slices.Equal(got, []string{priv.ID}) || n != 1 {
		t.Errorf("private = %v (%d), want [%s]", got, n, priv.ID)
	}
	if _, n := ids(""); n != 2 {
		t.Errorf("all = %d, want 2", n)
	}
	page, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner)})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range page.Posts {
		if want := map[string]posts.Visibility{pub.ID: posts.VisibilityLink, priv.ID: posts.VisibilityPrivate}[p.ID]; p.Visibility != want {
			t.Errorf("listed %s visibility = %q, want %q", p.ID, p.Visibility, want)
		}
	}

	_, err = f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Visibility: "secret"})
	assertValidation(t, err, "visibility")
	_, err = f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Visibility: "public"})
	assertValidation(t, err, "visibility")
	if want := "visibility: " + posts.VisibilityMessage(f.svc.Visibilities()); err.Error() != want {
		t.Errorf("filter err = %q, want %q", err, want)
	}
}
