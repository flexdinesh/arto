package account_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/account"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

func enableTeamSPA(f *fixture) {
	auth := authn.New(f.id, authn.Options{})
	mux := http.NewServeMux()
	account.New(account.Options{
		Identity: f.id, Auth: auth, Posts: f.posts, Notify: f.env.Notify,
		Onboarding: onboarding.New(f.id, f.posts), Now: f.clock.Now, Site: ui.Site{BaseURL: f.base},
	}).Register(mux)
	f.handler = auth.Middleware(mux)
}

func TestTeamlessOperatorSettings(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		enableTeamSPA(f)
		b := f.browser()
		b.session(t, admin.ID)
		f.teamless(t, admin.ID)
		for _, path := range []string{"/settings", "/settings/personas", "/settings/notifications"} {
			wantStatus(t, b.get(t, path), http.StatusNotFound)
			wantStatus(t, b.get(t, "/_/api/v1"+path), http.StatusNotFound)
		}
		wantStatus(t, b.post(t, "/settings/profile", url.Values{"display_name": {"Editor"}}), http.StatusNotFound)
	})
}

func TestTeamSPA(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		member := f.member(t, admin)
		other := f.env.Member(t, admin, "other@example.com", "Other")
		team := f.env.SharedTeam(t, admin, "Crew", admin, member)
		page := "/t/" + team.Slug + "/settings"
		api := "/t/" + team.Slug + "/_/api/v1/settings"
		remove := "/members/" + member.ID + "/remove"
		a, m, o := f.browser(), f.browser(), f.browser()
		a.session(t, admin.ID)
		m.session(t, member.ID)
		o.session(t, other.ID)

		wantStatus(t, f.browser().get(t, api), http.StatusUnauthorized)
		wantStatus(t, m.get(t, page), http.StatusOK)
		wantStatus(t, a.get(t, page+remove), http.StatusOK)
		for _, path := range []string{page, api} {
			wantStatus(t, o.get(t, path), http.StatusNotFound)
			wantStatus(t, o.get(t, path+remove), http.StatusNotFound)
			wantStatus(t, m.get(t, path+"/members/"+admin.ID+"/remove"), http.StatusNotFound)
			for _, id := range []string{admin.ID, other.ID} {
				wantStatus(t, a.get(t, path+"/members/"+id+"/remove"), http.StatusNotFound)
			}
		}

		const invitee = "invited@example.com"
		token := joinToken(t, a.post(t, page+"/invites", url.Values{"email": {invitee}}))
		wantStatus(t, a.post(t, page+"/invites", url.Values{"email": {"invalid"}}), http.StatusUnprocessableEntity)
		wantRedirect(t, m.post(t, page+"/notifications", url.Values{}), page+"?notice=team-notifications-saved#notifications")
		resp := m.get(t, api+"?notice=team-notifications-saved")
		wantStatus(t, resp, http.StatusOK)
		wantNoBody(t, resp, admin.Email, member.Email, invitee, token, `"invites"`, `"email"`)
		var roster struct {
			Admin       json.RawMessage
			Members     []struct{ Name string }
			PublishPush *bool
			Notice      string
		}
		if err := json.Unmarshal([]byte(resp.body), &roster); err != nil || roster.Admin != nil ||
			len(roster.Members) != 2 || roster.Members[0].Name != admin.DisplayName ||
			roster.PublishPush == nil || *roster.PublishPush || roster.Notice == "" {
			t.Fatalf("member roster: %+v, %v", roster, err)
		}
		resp = a.get(t, api)
		wantStatus(t, resp, http.StatusOK)
		wantBody(t, resp, member.Email, invitee, `"publishPush":true`, `"lastAdmin":true`)
		wantNoBody(t, resp, token, "/join/")
		if !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("admin roster must not be cached")
		}

		f.env.Persona(t, member.ID, "mo", "Mo")
		f.env.Post(t, posts.CreateInput{Actor: posts.Actor{UserID: member.ID, TeamID: team.ID},
			Persona: "mo", Title: "Hidden title", Visibility: posts.VisibilityPrivate, Status: posts.StatusPublished})
		resp = a.get(t, api+remove)
		wantStatus(t, resp, http.StatusOK)
		wantBody(t, resp, member.Email, `"private":1`)
		wantNoBody(t, resp, "Hidden title", invitee)
		wantRedirect(t, a.post(t, page+remove, url.Values{}), page+"?notice=team-member-removed")
		wantStatus(t, m.get(t, api), http.StatusNotFound)
		wantStatus(t, a.get(t, api+remove), http.StatusNotFound)
	})
}

func TestTeamSPAOff(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		enableTeamSPA(f)
		admin := f.setupAdmin(t)
		b := f.browser()
		b.session(t, admin.ID)
		api := "/t/" + f.env.InstallationTeam(t).Slug + "/_/api/v1/settings"
		wantStatus(t, b.get(t, api), http.StatusNotFound)
		wantStatus(t, b.get(t, api+"/members/"+admin.ID+"/remove"), http.StatusNotFound)
	})
}
