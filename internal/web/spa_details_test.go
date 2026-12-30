package web

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestSPADetailsAudience(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		author := e.Member(t, admin, "writer@example.com", "Writer")
		lead := e.Member(t, admin, "lead@example.com", "Lead")
		team := e.SharedTeam(t, admin, "Design", lead, author)
		actor := posts.Actor{UserID: author.ID, TeamID: team.ID}
		persona := e.Persona(t, author.ID, "agent", "Agent")
		p := e.Post(t, posts.CreateInput{
			Actor: actor, Persona: persona.Handle, Title: "Research", BodyMarkdown: "secret-source",
			Visibility: posts.VisibilityTeam, Status: posts.StatusDraft, Via: "pat:secret-key",
			CanonicalURL: "https://example.com/article",
		})
		h := spaTestHandler(e, author)
		path := spaAPI + "artifacts/" + strings.TrimPrefix(postURL(p), "/p/") + "/details"
		teamAdmin, outsider := e.Session(t, lead.ID), e.Session(t, admin.ID)
		spaGet(t, h, teamAdmin, path, http.StatusNotFound, nil)
		if _, err := e.Posts.SetStatus(t.Context(), actor, p.ID, posts.StatusPublished, via); err != nil {
			t.Fatal(err)
		}
		spaGet(t, h, outsider, path, http.StatusNotFound, nil)
		var member spaDetails
		spaGet(t, h, teamAdmin, path, 200, &member)
		if member.Owner != nil || !member.CanGroup || member.Canonical != "" || member.PublishedAt != nil {
			t.Fatalf("team admin received author data: %+v", member)
		}
		if _, err := e.Posts.SetVisibility(t.Context(), actor, p.ID, posts.VisibilityLink, via); err != nil {
			t.Fatal(err)
		}
		spaGet(t, h, "", path, http.StatusUnauthorized, nil)
		var shared spaDetails
		spaGet(t, h, outsider, path, 200, &shared)
		if shared.Owner != nil || shared.CanGroup || shared.Canonical != "" {
			t.Fatalf("link reader received member data: %+v", shared)
		}
		var own spaDetails
		body := spaGet(t, h, e.Session(t, author.ID), path, 200, &own)
		if own.Owner == nil || own.Owner.Preview == nil || own.Canonical != p.CanonicalURL || !own.CanGroup ||
			len(own.Owner.Revisions) != 3 || own.Owner.Revisions[0].Version != own.Version ||
			own.Owner.Revisions[1].Team != team.Name || strings.Contains(body, "secret-") {
			t.Fatalf("unexpected author projection: %s", body)
		}
	})
}

func TestSPADetailsFile(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, e *testkit.Env) {
		owner := e.Owner(t, "owner", "Owner")
		source := "value\nsecret-row\n"
		file, err := e.Posts.CreateArtifactFile(t.Context(), posts.CreateInput{
			Actor: e.Actor(owner.ID), Persona: e.Persona(t, owner.ID, "agent", "Agent").Handle, Format: posts.FormatCSV,
		}, posts.FileSource{Name: "example.csv", Text: &source}, posts.ValidateCSV)
		if err != nil {
			t.Fatal(err)
		}
		var detail spaDetails
		body := spaGet(t, spaTestHandler(e, owner), "", spaAPI+"artifacts/"+file.ID+"/details", 200, &detail)
		if detail.Owner == nil || detail.Owner.Preview != nil || detail.FileName != "example.csv" ||
			!slices.Contains(detail.Facts, spaFact{Label: "Data rows", Value: "1"}) || strings.Contains(body, "secret-row") {
			t.Fatalf("unexpected file metadata: %s", body)
		}
	})
}
