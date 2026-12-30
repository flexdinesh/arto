package agentops_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

type fixtureLinks struct{}

func (fixtureLinks) PostLinks(p posts.Post) (url, adminURL string) {
	adminURL = "fixture://artifact/" + p.ID
	if p.Status == posts.StatusPublished {
		url = adminURL
	}
	return url, adminURL
}

func (fixtureLinks) SiteURL(path string) string { return "fixture://local" + path }

func TestTrustedCallerOperations(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, kit *testkit.Env) {
		ctx := t.Context()
		owner := kit.Owner(t, "writer", "Writer")
		otherOwner := kit.Owner(t, "other", "Other")
		kit.Persona(t, owner.ID, "writer", "Writer")
		kit.Persona(t, otherOwner.ID, "other", "Other")
		ops := agentops.New(agentops.Options{
			Posts: kit.Posts, Media: kit.Media, Links: fixtureLinks{}, SiteDescription: "Engineering notes",
		})
		cli := agentops.Caller{UserID: owner.ID, TeamID: kit.Team(), Via: "cli"}
		stdio := agentops.Caller{UserID: owner.ID, TeamID: kit.Team(), Via: "stdio"}
		other := agentops.Caller{UserID: otherOwner.ID, TeamID: kit.Team(), Via: "cli"}

		if guide := ops.GetPostingGuide(); !strings.Contains(guide, "## About this site\n\nEngineering notes") {
			t.Error("guide is missing the site description")
		}
		personas, err := ops.ListPersonas(ctx, cli)
		if err != nil || len(personas.Personas) != 1 || personas.Personas[0].Handle != "writer" {
			t.Fatalf("personas = %+v, %v", personas, err)
		}
		if md := personas.Markdown(); !strings.Contains(md, "## Writer") || strings.Contains(md, "Other") {
			t.Errorf("persona resource = %q", md)
		}

		in := agentops.CreatePostInput{Persona: "writer", Title: "Local artifact", BodyMarkdown: "About the artifact.", Status: "draft", Format: "html"}
		_, err = ops.CreatePost(ctx, cli, in)
		requireError(t, err, "invalid artifact_html:")
		in.ArtifactHTML = "<!doctype html><html><head><title>Artifact</title></head><body>Artifact</body></html>"
		draft, err := ops.CreatePost(ctx, cli, in)
		if err != nil || draft.Status != "draft" || draft.URL != "" || draft.AdminURL != "fixture://artifact/"+draft.ID || draft.Version != 1 {
			t.Fatalf("draft = %+v, %v", draft, err)
		}
		got, err := ops.GetPost(ctx, stdio, agentops.GetPostInput{ID: draft.ID})
		if err != nil || got.ArtifactHTML != in.ArtifactHTML || got.BodyMarkdown != in.BodyMarkdown || got.AdminURL != draft.AdminURL || got.URL != "" {
			t.Fatalf("get = %+v, %v", got, err)
		}
		_, err = ops.GetPost(ctx, other, agentops.GetPostInput{ID: draft.ID})
		requireError(t, err, "not found")
		_, err = ops.GetPost(ctx, cli, agentops.GetPostInput{})
		requireError(t, err, "invalid id: required")
		status := "published"
		change := agentops.UpdatePostInput{ID: draft.ID, ExpectedVersion: got.Version, Status: &status, EditNote: "Ready to read"}
		_, err = ops.UpdatePost(ctx, other, change)
		requireError(t, err, "not found")
		second := kit.Post(t, posts.CreateInput{Actor: kit.Actor(owner.ID), Persona: "writer", Title: "Second", Status: posts.StatusDraft})
		kit.Clock.Advance(time.Second)
		published, err := ops.UpdatePost(ctx, stdio, change)
		if err != nil || published.Version != 2 || published.URL != draft.AdminURL || published.Status != status {
			t.Fatalf("published = %+v, %v", published, err)
		}
		_, err = ops.UpdatePost(ctx, cli, change)
		requireError(t, err, "It is now at version 2.")
		revs, err := kit.Posts.Revisions(ctx, kit.Actor(owner.ID), draft.ID)
		if err != nil || len(revs) != 2 || revs[0].Via != stdio.Via || revs[1].Via != cli.Via {
			t.Fatalf("revisions = %+v, %v", revs, err)
		}

		page, err := ops.ListPosts(ctx, cli, agentops.ListPostsInput{Limit: 1})
		if err != nil || page.Total != 2 || page.NextOffset != 1 || len(page.Items) != 1 || page.Items[0].ID != draft.ID || page.Items[0].URL != published.URL {
			t.Fatalf("first page = %+v, %v", page, err)
		}
		next, err := ops.ListPosts(ctx, cli, agentops.ListPostsInput{Limit: 1, Offset: page.NextOffset})
		if err != nil || next.Total != 2 || next.NextOffset != 0 || len(next.Items) != 1 || next.Items[0].ID != second.ID || next.Items[0].URL != "" {
			t.Fatalf("second page = %+v, %v", next, err)
		}
		hidden, err := ops.ListPosts(ctx, other, agentops.ListPostsInput{})
		if err != nil || hidden.Total != 0 || hidden.Items == nil || len(hidden.Items) != 0 {
			t.Fatalf("other owner's posts = %+v, %v", hidden, err)
		}

		data := base64.StdEncoding.EncodeToString(testkit.PNG(t, 1, 2))
		_, err = ops.UploadImage(ctx, cli, agentops.UploadImageInput{DataBase64: data})
		requireError(t, err, "invalid alt:")
		img, err := ops.UploadImage(ctx, cli, agentops.UploadImageInput{DataBase64: data, Alt: "Pixel"})
		if err != nil || !img.Created || img.URL != "fixture://local"+img.Path ||
			!strings.HasPrefix(img.Path, "/media/") || img.Markdown != "![Pixel]("+img.Path+")" {
			t.Fatalf("upload = %+v, %v", img, err)
		}
		dup, err := ops.UploadImage(ctx, stdio, agentops.UploadImageInput{DataBase64: data, Alt: "Different"})
		if err != nil || dup.Created || dup.ID != img.ID || dup.Markdown != img.Markdown {
			t.Fatalf("duplicate upload = %+v, %v", dup, err)
		}
		separate, err := ops.UploadImage(ctx, other, agentops.UploadImageInput{DataBase64: data, Alt: "Separate"})
		if err != nil || !separate.Created || separate.ID != img.ID || separate.Markdown != "![Separate]("+img.Path+")" {
			t.Fatalf("other owner's upload = %+v, %v", separate, err)
		}
	})
}

func TestMissingOwner(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, kit *testkit.Env) {
		ctx := t.Context()
		ops := agentops.New(agentops.Options{Posts: kit.Posts, Media: kit.Media, Links: fixtureLinks{}})
		owner := kit.Owner(t, "writer", "Writer")
		for caseName, c := range map[string]agentops.Caller{
			"no user": {TeamID: kit.Team(), Via: "cli"},
			"no team": {UserID: owner.ID, Via: "cli"},
		} {
			_, checkErr := ops.CheckPost(ctx, c, agentops.CheckPostInput{})
			_, createErr := ops.CreatePost(ctx, c, agentops.CreatePostInput{})
			_, updateErr := ops.UpdatePost(ctx, c, agentops.UpdatePostInput{})
			_, getErr := ops.GetPost(ctx, c, agentops.GetPostInput{})
			_, listErr := ops.ListPosts(ctx, c, agentops.ListPostsInput{})
			_, personasErr := ops.ListPersonas(ctx, c)
			_, uploadErr := ops.UploadImage(ctx, c, agentops.UploadImageInput{})
			for name, err := range map[string]error{
				"check": checkErr, "create": createErr, "update": updateErr, "get": getErr,
				"list": listErr, "personas": personasErr, "upload": uploadErr,
			} {
				if !errors.Is(err, agentops.ErrMissingOwner) {
					t.Errorf("%s %s: %v, want ErrMissingOwner", caseName, name, err)
				}
			}
		}
	})
}

// Agents say link; "unlisted", the name before ADR 0042, is rejected on
// create, update and the list filter with the allowed set. Local accepts
// private only.
func TestVisibilityInput(t *testing.T) {
	t.Parallel()
	t.Run("hosted", func(t *testing.T) {
		t.Parallel()
		testkit.EachDeployed(t, func(t *testing.T, kit *testkit.Env) {
			ctx := t.Context()
			owner := kit.Owner(t, "writer", "Writer")
			kit.Persona(t, owner.ID, "writer", "Writer")
			ops := agentops.New(agentops.Options{Posts: kit.Posts, Media: kit.Media, Links: fixtureLinks{}})
			c := agentops.Caller{UserID: owner.ID, TeamID: kit.Team(), Via: "oauth:writer"}
			want := "invalid visibility: " + posts.VisibilityMessage(kit.Posts.Visibilities())
			_, err := ops.CreatePost(ctx, c, agentops.CreatePostInput{Persona: "writer", Title: "Artifact", BodyMarkdown: "x", Visibility: "unlisted"})
			requireError(t, err, want)
			created, err := ops.CreatePost(ctx, c, agentops.CreatePostInput{Persona: "writer", Title: "Artifact", BodyMarkdown: "x", Visibility: "link"})
			if err != nil || created.Visibility != "link" {
				t.Fatalf("create link = %+v, %v", created, err)
			}
			alias := "unlisted"
			_, err = ops.UpdatePost(ctx, c, agentops.UpdatePostInput{ID: created.ID, Visibility: &alias})
			requireError(t, err, want)
			l, err := ops.ListPosts(ctx, c, agentops.ListPostsInput{Visibility: "link"})
			if err != nil || l.Total != 1 || l.Items[0].Visibility != "link" {
				t.Errorf("list link = %+v, %v", l, err)
			}
			for _, v := range []string{"unlisted", "public"} {
				_, err = ops.ListPosts(ctx, c, agentops.ListPostsInput{Visibility: v})
				requireError(t, err, "invalid visibility: "+agentops.VisibilityFilterMessage(kit.Posts.Visibilities()))
			}
		})
	})
	t.Run("local", func(t *testing.T) {
		t.Parallel()
		testkit.Each(t, func(t *testing.T, kit *testkit.Env) {
			ctx := t.Context()
			owner := kit.Owner(t, "writer", "Writer")
			kit.Persona(t, owner.ID, "writer", "Writer")
			ops := agentops.New(agentops.Options{Posts: kit.Posts, Media: kit.Media, Links: fixtureLinks{}, Local: true})
			c := agentops.Caller{UserID: owner.ID, TeamID: kit.Team(), Via: "cli"}
			want := "invalid visibility: " + posts.VisibilityMessage([]posts.Visibility{posts.VisibilityPrivate})
			for _, v := range []string{"link", "unlisted"} {
				_, err := ops.CreatePost(ctx, c, agentops.CreatePostInput{Persona: "writer", Title: "Artifact", BodyMarkdown: "x", Visibility: v})
				requireError(t, err, want)
				_, err = ops.ListPosts(ctx, c, agentops.ListPostsInput{Visibility: v})
				requireError(t, err, "invalid visibility: "+agentops.VisibilityFilterMessage([]posts.Visibility{posts.VisibilityPrivate}))
			}
			created, err := ops.CreatePost(ctx, c, agentops.CreatePostInput{Persona: "writer", Title: "Artifact", BodyMarkdown: "x"})
			if err != nil || created.Visibility != "private" {
				t.Fatalf("create default = %+v, %v", created, err)
			}
		})
	})
}

func requireError(t *testing.T, err error, fragment string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), fragment) {
		t.Fatalf("error = %v, want %q", err, fragment)
	}
}
