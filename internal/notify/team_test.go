package notify_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

// teamEvents maps first publishes to notify as app's publishEvents does
// (tests cannot import app).
type teamEvents struct{ svc *notify.Service }

func (e teamEvents) FirstPublishedTx(ctx context.Context, tx *store.WriteTx, ev posts.FirstPublished) error {
	p := ev.Post
	return e.svc.PostPublishedTx(ctx, tx, notify.Post{
		AuthorID: ev.AuthorID, TeamID: ev.TeamID, ID: p.ID, Via: ev.Via, Title: p.Title, Excerpt: p.Excerpt(),
		URL: linkpreview.PostPath(p), TeamVisible: p.IsTeam() || p.IsLink(),
	})
}

// newTeamFixture is newFixture with notify's Options.Teams set to teams,
// plus a posts service (teams as given) whose first publishes reach it.
func newTeamFixture(t *testing.T, env *testkit.Env, teams bool) (*fixture, *posts.Service) {
	t.Helper()
	p := newPushService(t)
	f := &fixture{env: env, push: p, sender: newSender(t, p), ctx: context.Background()}
	f.queue, f.svc = deliveryQueue(t, env, notify.Options{
		Now:           env.Clock.Now,
		AllowEndpoint: func(u *url.URL) bool { return strings.HasPrefix(u.String(), p.srv.URL+"/") },
		Teams:         teams,
	}, f.sender)
	ps := posts.NewService(env.DB, env.Search, posts.Options{
		Now: env.Clock.Now, PublicReads: true, Teams: teams, Events: teamEvents{f.svc},
	})
	return f, ps
}

func draft(t *testing.T, f *fixture, ps *posts.Service, author identity.User, persona string, v posts.Visibility) posts.Post {
	t.Helper()
	p, err := ps.Create(f.ctx, posts.CreateInput{
		Actor: f.env.Actor(author.ID), Persona: persona, Title: "Team news", BodyMarkdown: "hello world",
		Status: posts.StatusDraft, Visibility: v, Via: "web",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return p
}

// A team post's first publish reaches each other current, enabled member
// with team publishes on exactly once, even under concurrent publishers;
// removal, disabling and opting out after it was queued drop the delivery.
// Postgres too: single-send under concurrent writers is in the
// Postgres-required set.
func TestTeamPublishNotifiesOtherMembersOnce(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, env *testkit.Env) {
		f, ps := newTeamFixture(t, env, true)
		author := env.Admin(t, "author@example.com", "Author")
		persona := env.Persona(t, author.ID, "author", "Author").Handle
		users := map[string]identity.User{}
		for _, name := range []string{"mate", "quiet", "late", "leaver", "gone", "outsider"} {
			users[name] = env.Member(t, author, name+"@example.com", name)
		}
		// The outsider is only in another team.
		env.SharedTeam(t, author, "Other", users["outsider"])
		if _, err := env.Identity.RemoveTeamMember(f.ctx, author.ID, env.Team(), users["outsider"].ID, false); err != nil {
			t.Fatalf("RemoveTeamMember outsider: %v", err)
		}
		f.subscribe(t, author.ID, session(t, env, author.ID), "/author")
		for name, u := range users {
			f.subscribe(t, u.ID, session(t, env, u.ID), "/"+name)
		}
		if err := f.svc.SetTeamPublishes(f.ctx, users["quiet"].ID, env.Team(), false); err != nil {
			t.Fatalf("SetTeamPublishes quiet: %v", err)
		}

		p := draft(t, f, ps, author, persona, posts.VisibilityTeam)
		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			wg.Go(func() {
				_, errs[i] = ps.SetStatus(f.ctx, env.Actor(author.ID), p.ID, posts.StatusPublished, "web")
			})
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("SetStatus: %v", err)
			}
		}
		if n := pendingDeliveries(t, env); n != 4 {
			t.Fatalf("queued %d deliveries, want 4 (mate, late, leaver, gone)", n)
		}

		if err := f.svc.SetTeamPublishes(f.ctx, users["late"].ID, env.Team(), false); err != nil {
			t.Fatalf("SetTeamPublishes late: %v", err)
		}
		if _, err := env.Identity.RemoveTeamMember(f.ctx, author.ID, env.Team(), users["leaver"].ID, false); err != nil {
			t.Fatalf("RemoveTeamMember leaver: %v", err)
		}
		if err := env.Identity.SetDisabled(f.ctx, author.ID, users["gone"].ID, true); err != nil {
			t.Fatalf("SetDisabled gone: %v", err)
		}
		if n := f.deliver(t); n != 1 {
			t.Fatalf("delivered %d, want 1", n)
		}
		for _, path := range []string{"/author", "/quiet", "/late", "/leaver", "/gone", "/outsider"} {
			if n := f.push.count(path); n != 0 {
				t.Errorf("%s got %d notifications", path, n)
			}
		}
		if n := f.push.count("/mate"); n != 1 {
			t.Errorf("mate got %d notifications, want 1", n)
		}
		published, err := ps.Get(f.ctx, env.Actor(author.ID), p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if msgs := f.sender.messages(t); len(msgs) != 1 || msgs[0]["url"] != linkpreview.PostPath(published) {
			t.Fatalf("messages = %v", msgs)
		}
	})
}

// Which first publishes reach the author's and a teammate's devices.
func TestTeamPublishRules(t *testing.T) {
	t.Parallel()
	type hits struct{ author, mate int }
	publish := func(t *testing.T, f *fixture, ps *posts.Service, a posts.Actor, persona string, v posts.Visibility, via string) posts.Post {
		t.Helper()
		p, err := ps.Create(f.ctx, posts.CreateInput{
			Actor: a, Persona: persona, Title: "Team news", BodyMarkdown: "hello world",
			Status: posts.StatusPublished, Visibility: v, Via: via,
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		return p
	}
	// Each case first publishes a v post by via; again, if set, then
	// changes it, which must notify no one.
	cases := []struct {
		name  string
		teams bool
		v     posts.Visibility
		via   string
		want  hits
		again func(t *testing.T, f *fixture, ps *posts.Service, a posts.Actor, p posts.Post)
	}{
		{name: "private by agent", teams: true, v: posts.VisibilityPrivate, via: "mcp", want: hits{1, 0}},
		{name: "team by agent", teams: true, v: posts.VisibilityTeam, via: "mcp", want: hits{1, 1}},
		{name: "link by web", teams: true, v: posts.VisibilityLink, via: "web", want: hits{0, 1}},
		{name: "raise after publish", teams: true, v: posts.VisibilityPrivate, via: "web", want: hits{0, 0},
			again: func(t *testing.T, f *fixture, ps *posts.Service, a posts.Actor, p posts.Post) {
				if _, err := ps.SetVisibility(f.ctx, a, p.ID, posts.VisibilityTeam, "web"); err != nil {
					t.Fatalf("SetVisibility: %v", err)
				}
			}},
		{name: "republish", teams: true, v: posts.VisibilityTeam, via: "mcp", want: hits{1, 1},
			again: func(t *testing.T, f *fixture, ps *posts.Service, a posts.Actor, p posts.Post) {
				for _, s := range []posts.Status{posts.StatusDraft, posts.StatusPublished} {
					if _, err := ps.SetStatus(f.ctx, a, p.ID, s, "mcp"); err != nil {
						t.Fatalf("SetStatus %s: %v", s, err)
					}
				}
			}},
		{name: "teams off: link by agent", teams: false, v: posts.VisibilityLink, via: "mcp", want: hits{1, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			each := testkit.EachDeployed
			if tc.teams {
				each = func(t *testing.T, fn func(t *testing.T, env *testkit.Env)) {
					testkit.EachDeployedWith(t, testkit.Options{Teams: true}, fn)
				}
			}
			each(t, func(t *testing.T, env *testkit.Env) {
				f, ps := newTeamFixture(t, env, tc.teams)
				author := env.Admin(t, "author@example.com", "Author")
				mate := env.Member(t, author, "mate@example.com", "Mate")
				f.subscribe(t, author.ID, session(t, env, author.ID), "/author")
				f.subscribe(t, mate.ID, session(t, env, mate.ID), "/mate")
				persona := env.Persona(t, author.ID, "author", "Author").Handle
				a := env.Actor(author.ID)
				count := func() hits {
					f.deliver(t)
					return hits{f.push.count("/author"), f.push.count("/mate")}
				}
				p := publish(t, f, ps, a, persona, tc.v, tc.via)
				if got := count(); got != tc.want {
					t.Fatalf("first publish hits = %+v, want %+v", got, tc.want)
				}
				if tc.again == nil {
					return
				}
				tc.again(t, f, ps, a, p)
				if got := count(); got != tc.want {
					t.Fatalf("after change hits = %+v, want %+v (unchanged)", got, tc.want)
				}
			})
		})
	}
}

// Team publish preferences belong to enabled members of the team; anyone
// else (and everyone while teams are off) gets ErrNotFound.
func TestTeamPublishesPreference(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, env *testkit.Env) {
		f, _ := newTeamFixture(t, env, true)
		admin := env.Admin(t, "admin@example.com", "Admin")
		member := env.Member(t, admin, "member@example.com", "Member")
		gone := env.Member(t, admin, "gone@example.com", "Gone")
		other := env.Member(t, admin, "other@example.com", "Other")
		otherTeam := env.SharedTeam(t, admin, "Other", other)
		if err := env.Identity.SetDisabled(f.ctx, admin.ID, gone.ID, true); err != nil {
			t.Fatal(err)
		}

		if on, err := f.svc.TeamPublishes(f.ctx, member.ID, env.Team()); err != nil || !on {
			t.Fatalf("default TeamPublishes = %v, %v; want true", on, err)
		}
		if err := f.svc.SetTeamPublishes(f.ctx, member.ID, env.Team(), false); err != nil {
			t.Fatal(err)
		}
		if on, err := f.svc.TeamPublishes(f.ctx, member.ID, env.Team()); err != nil || on {
			t.Fatalf("after off TeamPublishes = %v, %v; want false", on, err)
		}

		for name, c := range map[string]struct{ user, team string }{
			"non-member":      {member.ID, otherTeam.ID},
			"disabled member": {gone.ID, env.Team()},
			"unknown team":    {member.ID, "nope"},
		} {
			if _, err := f.svc.TeamPublishes(f.ctx, c.user, c.team); !errors.Is(err, notify.ErrNotFound) {
				t.Errorf("%s TeamPublishes = %v, want ErrNotFound", name, err)
			}
			if err := f.svc.SetTeamPublishes(f.ctx, c.user, c.team, true); !errors.Is(err, notify.ErrNotFound) {
				t.Errorf("%s SetTeamPublishes = %v, want ErrNotFound", name, err)
			}
		}
		for field, c := range map[string]struct{ user, team string }{
			"user": {"", env.Team()},
			"team": {member.ID, ""},
		} {
			var ve *notify.ValidationError
			if _, err := f.svc.TeamPublishes(f.ctx, c.user, c.team); !errors.As(err, &ve) || ve.Field != field {
				t.Errorf("TeamPublishes empty %s = %v", field, err)
			}
			if err := f.svc.SetTeamPublishes(f.ctx, c.user, c.team, true); !errors.As(err, &ve) || ve.Field != field {
				t.Errorf("SetTeamPublishes empty %s = %v", field, err)
			}
		}
	})
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f, _ := newTeamFixture(t, env, false)
		admin := env.Admin(t, "admin@example.com", "Admin")
		if _, err := f.svc.TeamPublishes(f.ctx, admin.ID, env.Team()); !errors.Is(err, notify.ErrNotFound) {
			t.Errorf("teams off TeamPublishes = %v, want ErrNotFound", err)
		}
		if err := f.svc.SetTeamPublishes(f.ctx, admin.ID, env.Team(), false); !errors.Is(err, notify.ErrNotFound) {
			t.Errorf("teams off SetTeamPublishes = %v, want ErrNotFound", err)
		}
	})
}
