package agentops_test

import (
	"context"
	"testing"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func teamOf(context.Context, string, string) (agentops.TeamRef, error) {
	return agentops.TeamRef{Slug: "default-team", Name: "Default team"}, nil
}

// Team posts in agent results: with teams on a team post reads as team and
// agents may set team; off, and always in local mode, it reads as private
// and team is refused. A scope outside mine and team is refused.
func TestTeamProjection(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, kit *testkit.Env) {
		ctx := t.Context()
		author := kit.Owner(t, "author", "Author")
		kit.Persona(t, author.ID, "alice", "Alice")
		offPosts := posts.NewService(kit.DB, kit.Search, posts.Options{Now: kit.Clock.Now, PublicReads: true})
		on := agentops.New(agentops.Options{Posts: kit.Posts, Media: kit.Media, Links: fixtureLinks{}, TeamOf: teamOf})
		off := agentops.New(agentops.Options{Posts: offPosts, Media: kit.Media, Links: fixtureLinks{}})
		local := agentops.New(agentops.Options{Posts: kit.Posts, Media: kit.Media, Links: fixtureLinks{}, Local: true, TeamOf: teamOf})
		if !on.TeamsEnabled() || off.TeamsEnabled() || local.TeamsEnabled() {
			t.Fatal("TeamsEnabled: want on only for the hosted teams-on service")
		}
		c := agentops.Caller{UserID: author.ID, TeamID: kit.Team(), Via: "oauth:author"}
		p := kit.Post(t, posts.CreateInput{
			Actor: kit.Actor(author.ID), Persona: "alice", Title: "Roadmap",
			Status: posts.StatusPublished, Visibility: posts.VisibilityTeam,
		})

		for name, ops := range map[string]*agentops.Service{"on": on, "off": off, "local": local} {
			want := "private"
			if name == "on" {
				want = "team"
			}
			got, err := ops.GetPost(ctx, c, agentops.GetPostInput{ID: p.ID})
			if err != nil || got.Visibility != want || !got.Mine || got.Author != "Author" {
				t.Fatalf("%s get = %s mine %v author %q, %v", name, got.Visibility, got.Mine, got.Author, err)
			}
			l, err := ops.ListPosts(ctx, c, agentops.ListPostsInput{})
			if err != nil || len(l.Items) != 1 || l.Items[0].Visibility != want {
				t.Fatalf("%s list = %+v, %v", name, l, err)
			}
			_, err = ops.ListPosts(ctx, c, agentops.ListPostsInput{Scope: "everyone"})
			requireError(t, err, "invalid scope: "+agentops.ScopeFilterMessage)
		}

		created, err := on.CreatePost(ctx, c, agentops.CreatePostInput{Persona: "alice", Title: "Artifact", BodyMarkdown: "x", Visibility: "team"})
		if err != nil || created.Visibility != "team" {
			t.Fatalf("on create team = %+v, %v", created, err)
		}
		_, err = off.CreatePost(ctx, c, agentops.CreatePostInput{Persona: "alice", Title: "Artifact", BodyMarkdown: "x", Visibility: "team"})
		requireError(t, err, "invalid visibility: "+posts.VisibilityMessage(offPosts.SettableVisibilities()))
	})
}
