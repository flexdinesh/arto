package posts_test

import (
	"context"
	"maps"
	"reflect"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

// trio is three real owners on one database, created the way env's mode
// does (deployed: from is the admin, to and third members).
type trio struct {
	env             *testkit.Env
	svc             *posts.Service
	from, to, third string
}

func newTrio(t *testing.T, env *testkit.Env) trio {
	t.Helper()
	from := env.Owner(t, "from", "From")
	to := env.Owner(t, "to", "To")
	third := env.Owner(t, "third", "Third")
	return trio{env: env, svc: env.Posts, from: from.ID, to: to.ID, third: third.ID}
}

func TestInstanceStats(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, checkInstanceStats)
}

func checkInstanceStats(t *testing.T, env *testkit.Env) {
	ctx := context.Background()
	u := newTrio(t, env)
	if st, err := u.svc.InstanceStats(ctx); err != nil || st != (posts.InstanceStats{}) {
		t.Fatalf("empty instance = %+v %v", st, err)
	}

	u.env.Persona(t, u.from, "alice", "Alice")
	u.env.Persona(t, u.to, "bob", "Bob")
	u.env.Persona(t, u.to, "old", "Old")
	if _, err := u.svc.SetPersonaArchived(ctx, u.to, "old", true); err != nil {
		t.Fatal(err)
	}
	u.env.Post(t, posts.CreateInput{Actor: u.env.Actor(u.from), Persona: "alice", Visibility: posts.VisibilityLink})
	u.env.Post(t, posts.CreateInput{Actor: u.env.Actor(u.from), Persona: "alice", Status: posts.StatusDraft, Visibility: posts.VisibilityLink})
	u.env.Post(t, posts.CreateInput{Actor: u.env.Actor(u.to), Persona: "bob", Visibility: posts.VisibilityPrivate})
	u.env.Post(t, posts.CreateInput{Actor: u.env.Actor(u.to), Persona: "bob", Visibility: posts.VisibilityLink})

	st, err := u.svc.InstanceStats(ctx)
	want := posts.InstanceStats{Posts: 4, Published: 3, LinkPublished: 2, Personas: 2}
	if err != nil || st != want {
		t.Errorf("stats = %+v %v, want %+v", st, err, want)
	}
}

// TestTeamCounts: per-team artifact counts, drafts included; a team without
// posts is absent. The DTO holds counts only, never content.
func TestTeamCounts(t *testing.T) {
	t.Parallel()
	for i := range reflect.TypeFor[posts.TeamCount]().NumField() {
		if f := reflect.TypeFor[posts.TeamCount]().Field(i); f.Type.Kind() != reflect.Int {
			t.Errorf("TeamCount.%s is %s: counts only", f.Name, f.Type)
		}
	}
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, env *testkit.Env) {
		ctx := context.Background()
		if got, err := env.Posts.TeamCounts(ctx); err != nil || len(got) != 0 {
			t.Fatalf("empty instance = %+v %v", got, err)
		}
		admin := env.Admin(t, "root@example.com", "Root")
		author := env.Member(t, admin, "ann@example.com", "Ann")
		design := env.SharedTeam(t, admin, "Design", author)
		empty := env.SharedTeam(t, admin, "Empty", author)
		env.Persona(t, author.ID, "ann", "Ann")
		mk := func(team string, st posts.Status) posts.Post {
			return env.Post(t, posts.CreateInput{Actor: posts.Actor{UserID: author.ID, TeamID: team}, Persona: "ann", Status: st, Visibility: posts.VisibilityPrivate})
		}
		mk(env.Team(), posts.StatusPublished)
		mk(env.Team(), posts.StatusDraft)
		mk(design.ID, posts.StatusPublished)
		got, err := env.Posts.TeamCounts(ctx)
		want := map[string]posts.TeamCount{
			store.DefaultTeamID: {Artifacts: 2, Published: 1},
			design.ID:           {Artifacts: 1, Published: 1},
		}
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("counts = %+v %v, want %+v", got, err, want)
		}
		if _, ok := got[empty.ID]; ok {
			t.Errorf("team without posts listed: %+v", got)
		}
	})
}
