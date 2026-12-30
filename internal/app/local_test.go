package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestLocalBootstrapRollbackAndRestart(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "arto.db")
	db, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sqliteExec(t, db, `CREATE TRIGGER fail_completion BEFORE UPDATE ON installation
		WHEN NEW.bootstrap_complete = 1 BEGIN SELECT RAISE(ABORT, 'injected bootstrap failure'); END`)
	if handler, closeDB, err := OpenLocal(ctx, localConfig(path), LocalOptions{}); err == nil ||
		!strings.Contains(err.Error(), "injected bootstrap failure") || handler != nil || closeDB != nil {
		t.Fatalf("failed bootstrap exposed a product handler or returned the wrong error: %v", err)
	}
	for _, table := range []string{"users", "personas", "team_post_preferences", "posts", "post_revisions", "posts_fts"} {
		wantCount(t, db, "SELECT count(*) FROM "+table, 0)
	}
	wantCount(t, db, "SELECT count(*) FROM installation WHERE mode IS NULL AND owner_id IS NULL AND bootstrap_complete = 0", 1)
	sqliteExec(t, db, "DROP TRIGGER fail_completion")

	t.Run("concurrent retry", func(t *testing.T) {
		for range 6 {
			t.Run("open", func(t *testing.T) {
				t.Parallel()
				_, closeDB, err := OpenLocal(t.Context(), localConfig(path), LocalOptions{})
				if err != nil {
					t.Fatal(err)
				}
				closeDB()
			})
		}
	})

	var ownerID, teamID string
	if err := db.Read.QueryRowContext(ctx, "SELECT owner_id, team_id FROM installation WHERE mode = 'local' AND bootstrap_complete = 1").Scan(&ownerID, &teamID); err != nil {
		t.Fatal(err)
	}
	actor := posts.Actor{UserID: ownerID, TeamID: teamID}
	wantCount(t, db, "SELECT count(*) FROM users", 1)
	wantCount(t, db, "SELECT count(*) FROM personas", 1)
	// No override row: new local posts are private by the rule.
	wantCount(t, db, "SELECT count(*) FROM team_post_preferences", 0)
	wantCount(t, db, "SELECT count(*) FROM posts_fts WHERE posts_fts MATCH 'terminal'", 1)
	wantCount(t, db, "SELECT count(*) FROM post_revisions", 1)
	// Local mode stores no credentials: the deployed tables stay empty.
	for _, table := range []string{"sessions", "password_credentials", "google_identities", "invites",
		"setup_token", "oauth_clients", "oauth_connections", "oauth_consents", "oauth_sessions", "oauth_pending",
		"oauth_keys", "push_keys", "push_subscriptions"} {
		wantCount(t, db, "SELECT count(*) FROM "+table, 0)
	}
	wantCount(t, db, `SELECT count(*) FROM users WHERE email IS NULL AND email_normalized IS NULL AND role = 'admin'`, 1)

	svc := posts.NewService(db, posts.NewSQLiteIndex(db), posts.Options{})
	search := func(query string) posts.SearchPage {
		t.Helper()
		page, err := svc.Search(ctx, posts.SearchQuery{Actor: actor, Q: query})
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	page := search("terminal")
	if len(page.Hits) != 1 {
		t.Fatalf("welcome search got %d hits", len(page.Hits))
	}
	post := page.Hits[0].Post
	if post.Title != "Welcome to Arto" || post.Version != 1 || post.PublishedAt.IsZero() ||
		post.Format != posts.FormatPage || post.Visibility != posts.VisibilityPrivate ||
		!strings.Contains(post.BodyHTML, "<h2") {
		t.Fatalf("seeded post has unexpected metadata or render: %s v%d %s %s", post.ID, post.Version, post.Format, post.Visibility)
	}
	revision, err := svc.Revision(ctx, actor, post.ID, 1)
	if err != nil || revision.BodyMarkdown != post.BodyMarkdown || revision.Via != "local-bootstrap" {
		t.Fatalf("unexpected initial revision: %v", err)
	}
	personas, err := svc.Personas(ctx, ownerID, true)
	if err != nil || len(personas) != 1 || personas[0].Handle != post.Persona.Handle {
		t.Fatalf("welcome persona = %+v, err = %v", personas, err)
	}
	var personaID int64
	if err := db.Read.QueryRowContext(ctx, "SELECT id FROM personas").Scan(&personaID); err != nil {
		t.Fatal(err)
	}
	persona, err := svc.UpdatePersona(ctx, ownerID, post.Persona.Handle, posts.PersonaInput{Handle: "notes", Name: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	title := "My local notes"
	if _, err := svc.Update(ctx, posts.UpdateInput{Actor: actor, ID: post.ID, ExpectedVersion: post.Version, Title: &title}); err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		t.Helper()
		_, closeDB, err := OpenLocal(ctx, localConfig(path), LocalOptions{})
		if err != nil {
			t.Fatal(err)
		}
		closeDB()
	}
	reopen()
	edited, err := svc.Get(ctx, actor, post.ID)
	if err != nil || edited.Title != title || edited.Version != 2 || edited.Persona.Handle != persona.Handle {
		t.Fatalf("restart lost an edit or changed the owner/post ID: %+v, %v", edited, err)
	}
	var stablePersonaID int64
	if err := db.Read.QueryRowContext(ctx, "SELECT id FROM personas").Scan(&stablePersonaID); err != nil || stablePersonaID != personaID {
		t.Fatalf("persona ID after restart = %d, wanted %d (%v)", stablePersonaID, personaID, err)
	}
	if err := svc.Delete(ctx, actor, post.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeletePersona(ctx, ownerID, persona.Handle); err != nil {
		t.Fatal(err)
	}
	reopen()
	for _, table := range []string{"personas", "posts", "post_revisions", "posts_fts"} {
		wantCount(t, db, "SELECT count(*) FROM "+table, 0)
	}
	wantCount(t, db, "SELECT count(*) FROM users", 1)
	wantCount(t, db, "SELECT count(*) FROM installation JOIN users ON users.id = installation.owner_id WHERE bootstrap_complete = 1", 1)
	if len(search("terminal").Hits) != 0 {
		t.Fatal("deleted welcome page is still searchable")
	}
}

func TestLocalPersistedModeMismatch(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "data", "arto.db")
	db, err := store.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.ClaimDeployed(t.Context()); err != nil {
		t.Fatal(err)
	}
	handler, closeDB, err := OpenLocal(t.Context(), localConfig(path), LocalOptions{})
	if !errors.Is(err, store.ErrModeConflict) || !strings.Contains(err.Error(), "the database is in deployed mode and cannot serve local mode") ||
		handler != nil || closeDB != nil {
		t.Fatalf("persisted mode mismatch returned handler or wrong error: %v", err)
	}
	wantCount(t, db, "SELECT count(*) FROM users", 0)
}

func TestLocalRegistrationUsesOnlyPersistedOwner(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "arto.db")
	handler, closeDB, err := OpenLocal(ctx, localConfig(path), LocalOptions{
		LinkScheme: "arto-dev",
		RegisterAgent: func(mux *http.ServeMux, ops *agentops.Service) {
			mux.HandleFunc("POST /list", func(w http.ResponseWriter, r *http.Request) {
				u, ok := authn.User(r.Context())
				if !ok || u.Email != "" || u.IsAdmin() || len(authn.SessionKey(r.Context())) != 0 {
					t.Fatalf("local request resolved an unexpected identity: %+v", u)
				}
				team, ok := authn.Team(r.Context())
				if !ok || team.Team.ID != store.DefaultTeamID {
					t.Fatalf("local request resolved an unexpected team: %+v", team)
				}
				res, err := ops.ListPosts(r.Context(), agentops.Caller{UserID: u.ID, TeamID: team.Team.ID, Via: "cli"}, agentops.ListPostsInput{})
				if err != nil || len(res.Items) != 1 || res.Items[0].Title != "Welcome to Arto" ||
					res.Items[0].URL != "arto-dev://artifact/"+res.Items[0].ID {
					t.Fatalf("local agent got %+v, %v", res, err)
				}
				w.WriteHeader(http.StatusNoContent)
			})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDB)
	db, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// Another user in the owner's team: membership alone grants no access.
	storetest.InsertOwner(t, db, "other", "Other", time.Unix(0, 0))
	other := posts.Actor{UserID: "other", TeamID: store.DefaultTeamID}
	postSvc := posts.NewService(db, posts.NewSQLiteIndex(db), posts.Options{})
	persona, err := postSvc.EnsureDefaultPersona(ctx, "other", "Other")
	if err != nil {
		t.Fatal(err)
	}
	post, err := postSvc.Create(ctx, posts.CreateInput{
		Actor: other, Persona: persona.Handle, Title: "Other page",
		BodyMarkdown: "Another owner's content.", Visibility: posts.VisibilityPrivate,
	})
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := testMedia(t, db, jobs.NewSQLite).Upload(ctx, media.Owner{TeamID: other.TeamID, UserID: other.UserID}, media.UploadInput{
		Data: testkit.PNG(t, 4, 4), Alt: "Other image",
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/", http.StatusOK},
		{"GET", "/settings/personas", http.StatusOK},
		{"GET", "/settings/personas/" + persona.Handle, http.StatusNotFound},
		{"GET", "/p/" + post.Slug + "--" + post.ID, http.StatusNotFound},
		{"GET", img.Path(), http.StatusNotFound},
		{"POST", LocalAgentPath + "/list?owner=other", http.StatusNotFound},
		{"POST", LocalAgentOrigin + LocalAgentPath + "/list?owner=other", http.StatusNoContent},
		{"POST", "/mcp", http.StatusNotFound},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer other")
		req.AddCookie(&http.Cookie{Name: "arto_session", Value: "other"})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%s %s returned %d, wanted %d", tc.method, tc.path, rec.Code, tc.status)
		}
		if strings.Contains(rec.Body.String(), post.Title) || rec.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s %s exposed another owner or set an identity cookie", tc.method, tc.path)
		}
		if tc.path == "/settings/personas" && strings.Contains(rec.Body.String(), "/settings/personas/"+persona.Handle) {
			t.Error("local settings listed another owner's persona")
		}
	}
	_, err = postSvc.Get(context.Background(), posts.Actor{}, post.ID)
	if err == nil || errors.Is(err, posts.ErrNotFound) {
		t.Fatalf("empty owner get = %v, wanted validation error", err)
	}
}

func sqliteExec(t *testing.T, db *store.DB, statement string) {
	t.Helper()
	if _, err := db.Write.ExecContext(t.Context(), statement); err != nil {
		t.Fatal(err)
	}
}

func wantCount(t *testing.T, db *store.DB, query string, want int) {
	t.Helper()
	var got int
	if err := db.Read.QueryRowContext(t.Context(), query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s = %d, wanted %d (%v)", query, got, want, err)
	}
}
