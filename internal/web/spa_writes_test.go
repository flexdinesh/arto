package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestSPAMutationBoundary(t *testing.T) {
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		user := e.Member(t, admin, "reader@example.com", "Reader")
		team := e.SharedTeam(t, admin, "Design", user)
		token := e.Session(t, user.ID)
		h := spaTestHandler(e, identity.User{})
		const form = "application/x-www-form-urlencoded; charset=UTF-8"
		for _, path := range []string{
			spaAPI + "groups/new", "/t/" + team.Slug + spaAPI + "groups/new",
			spaAPI + "groups/group", spaAPI + "artifacts/entry/metadata", spaAPI + "artifacts/entry/add-to",
		} {
			for _, tc := range []struct {
				token, origin, kind string
				status              int
			}{
				{"", "https://example.com", form, 401},
				{token, "https://other.example", form, 403},
				{token, "https://example.com", "application/json", 415},
				{token, "https://example.com", "", 415},
			} {
				r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("title=Private+collection"))
				r.Header.Set("Content-Type", tc.kind)
				r.Header.Set("Origin", tc.origin)
				if tc.token != "" {
					r.AddCookie(&http.Cookie{Name: "arto_session", Value: tc.token})
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != tc.status || w.Header().Get("Cache-Control") != privateCache || !json.Valid(w.Body.Bytes()) {
					t.Fatalf("POST %s: want private %d, got %d %v %.200s", path, tc.status, w.Code, w.Header(), w.Body.String())
				}
			}
		}
		// A team in the session cookie must never choose the write destination.
		r := httptest.NewRequest(http.MethodPost, spaAPI+"groups/new?kind=collection", strings.NewReader("title=Misrouted"))
		r.AddCookie(&http.Cookie{Name: "arto_session", Value: token})
		r.Header.Set("Content-Type", form)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("unscoped write: got %d, want 404", w.Code)
		}
	})
}
