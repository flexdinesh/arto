package admin_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

const apiPrefix = "/_/api/v1"

func TestAdminReactAccess(t *testing.T) {
	t.Parallel()
	for _, teams := range []bool{false, true} {
		eachFixture(t, options{teams: teams}, func(t *testing.T, f *fixture) {
			member := f.member(t, "member@example.com", "Member")
			team := "/admin/teams/" + f.env.InstallationTeam(t).ID
			paths := []string{"/admin", "/admin/users", "/admin/settings"}
			off := []string{"/admin/invites"}
			if teams {
				paths = append(paths, "/admin/teams", team)
				off = append(off, "/admin/teams/missing")
			} else {
				paths = append(paths, "/admin/invites")
				off = []string{"/admin/teams", team}
			}
			for _, path := range off {
				wantStatus(t, f.get(t, path), http.StatusNotFound)
				wantStatus(t, f.get(t, apiPrefix+path), http.StatusNotFound)
			}
			entry, err := ui.ReactEntry()
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range paths {
				doc := f.get(t, path)
				wantStatus(t, doc, http.StatusOK)
				wantContains(t, doc.body, entry.Module, `id="root"`, "data-signed-in", "data-section")
				wantNotContains(t, doc.body, member.Email)
				check := func(want int, headers map[string]string) {
					t.Helper()
					r := f.do(t, http.MethodGet, apiPrefix+path, nil, headers)
					wantStatus(t, r, want)
					if !json.Valid([]byte(r.body)) || r.Header().Get("Cache-Control") != "private, no-store" || !strings.HasPrefix(r.Header().Get("Content-Type"), "application/json") {
						t.Fatalf("bad response for %s: %v %s", path, r.Header(), r.body)
					}
					if want != http.StatusOK {
						wantNotContains(t, r.body, member.Email, adminEmail)
					}
				}
				check(http.StatusOK, sameOrigin)
				check(http.StatusForbidden, map[string]string{"Sec-Fetch-Site": "cross-site"})
				f.signIn(t, member.ID)
				check(http.StatusNotFound, sameOrigin)
				wantStatus(t, f.get(t, path), http.StatusNotFound)
				f.signOut()
				check(http.StatusUnauthorized, sameOrigin)
				wantRedirect(t, f.get(t, path), "/login?next="+url.QueryEscape(path))
				f.signIn(t, f.admin.ID)
			}
		})
	}
}

func TestAdminReactNativeForms(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		member := f.member(t, "member@example.com", "Member")
		bad := f.post(t, "/admin/invites", url.Values{"email": {"invalid-address"}})
		wantStatus(t, bad, http.StatusUnprocessableEntity)
		if res := formResponse(t, bad.body); res.Path != "/admin/invites" || res.Values["email"] != "invalid-address" || res.Errors["email"] == "" || res.Link != nil {
			t.Fatalf("refused invitation = %+v", res)
		}
		token := joinToken(t, f.post(t, "/admin/invites", url.Values{"email": {"new@example.com"}}))
		reset := f.post(t, "/admin/users/"+member.ID+"/password-link", nil)
		wantStatus(t, reset, http.StatusOK)
		wantContains(t, reset.body, "/set-password?token=")
		if reset.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable password link")
		}
		for _, path := range []string{"/admin/invites", "/admin/users"} {
			wantNotContains(t, f.get(t, apiPrefix+path).body, token, "/join/", "/set-password")
		}
		const settings = "/admin/settings"
		wantRedirect(t, f.post(t, settings, url.Values{"password_signup": {"on"}}), settings)
		data := f.get(t, apiPrefix+settings)
		wantContains(t, data.body, `"passwordSignup":true`)
		wantNotContains(t, data.body, "Settings saved")
		wantContains(t, f.get(t, settings).body, "Settings saved")
		wantNotContains(t, f.get(t, settings).body, "Settings saved")
	})
}

func TestAdminReactTeamCounts(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		lead := f.member(t, "lead@example.com", "Team Lead")
		f.post(t, "/admin/teams", url.Values{"name": {"Infra"}, "email": {lead.Email}})
		team := f.adminTeam(t, "Infra").Team
		f.env.Persona(t, lead.ID, "writer", "Writer")
		secret := f.env.Post(t, posts.CreateInput{Actor: posts.Actor{UserID: lead.ID, TeamID: team.ID}, Persona: "writer", Title: "Secret roadmap", Visibility: posts.VisibilityTeam})
		token := joinToken(t, f.post(t, "/admin/teams", url.Values{"name": {"Pending"}, "email": {"new@example.com"}}))
		for _, path := range []string{"/admin", "/admin/teams", "/admin/teams/" + team.ID} {
			r := f.get(t, apiPrefix+path)
			wantStatus(t, r, http.StatusOK)
			wantContains(t, r.body, "Infra", `"artifacts":1`)
			wantNotContains(t, r.body, "Secret roadmap", secret.ID, lead.Email, lead.DisplayName, "new@example.com", token)
		}
		detail := f.get(t, apiPrefix+"/admin/teams/"+f.adminTeam(t, "Pending").Team.ID)
		wantContains(t, detail.body, "new@example.com", `"canIssue":true`)
		wantNotContains(t, detail.body, token, "/join/")
	})
}
