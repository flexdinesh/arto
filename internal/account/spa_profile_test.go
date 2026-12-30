package account_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/account"
	"github.com/flexdinesh/arto/internal/agentsetup"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
)

const profileAPI = "/_/api/v1/settings"

func profileBrowser(f *fixture) *browser {
	auth := authn.New(f.id, authn.Options{})
	mux := http.NewServeMux()
	account.New(account.Options{
		Identity: f.id, Auth: auth, Posts: f.posts, Notify: f.env.Notify,
		Now: f.clock.Now, Onboarding: onboarding.New(f.id, f.posts), Site: ui.Site{Name: "testsite", BaseURL: f.base},
	}).Register(mux)
	f.handler = auth.Middleware(mux)
	return f.browser()
}

func TestProfileSPAIsolation(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		member := f.member(t, admin)
		f.env.Persona(t, member.ID, "secret", "Secret persona")
		mine := f.connection(t, admin.ID, "private-client-id", "My client")
		other := f.connection(t, member.ID, "other-client-id", "Other client")
		b := profileBrowser(f)
		wantStatus(t, b.get(t, profileAPI), http.StatusUnauthorized)
		b.session(t, admin.ID)
		wantStatus(t, b.get(t, profileAPI+"/agents"), http.StatusNotFound)
		wantStatus(t, b.get(t, "/settings/personas/secret"), http.StatusNotFound)
		wantStatus(t, b.get(t, profileAPI+"/personas/secret"), http.StatusNotFound)
		wantStatus(t, b.do(t, http.MethodGet, profileAPI, nil, map[string]string{"Sec-Fetch-Site": "cross-site"}), http.StatusForbidden)

		form := url.Values{"name": {"Own persona"}, "handle": {"mine"}, "brief": {"Private writing notes"}}
		wantRedirect(t, b.post(t, "/settings/personas", form), "/settings/personas?notice=persona-created")
		for _, tc := range []struct {
			path         string
			want, hidden []string
		}{
			{"", []string{adminEmail, `"hasPassword":true`, `"visibilityOptions":[]`}, []string{member.Email, adminPass}},
			{"/personas", []string{"Own persona"}, []string{"Secret persona", "Private writing notes"}},
			{"/personas/mine", []string{"Private writing notes"}, []string{"Secret persona"}},
			{"/connections", []string{mine.ID, mine.ClientName, `"revocable":true`}, []string{other.ID, other.ClientName, mine.ClientID}},
		} {
			res := b.get(t, profileAPI+tc.path+"?user_id="+member.ID)
			wantStatus(t, res, http.StatusOK)
			if !json.Valid([]byte(res.body)) || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
				t.Fatalf("%s: expected uncached JSON", tc.path)
			}
			wantBody(t, res, tc.want...)
			wantNoBody(t, res, tc.hidden...)
		}
		wantRedirect(t, b.post(t, "/settings/connections/"+mine.ID+"/revoke", nil), "/settings/connections?notice=connection-revoked")
		wantBody(t, b.get(t, profileAPI+"/connections"), `"revocable":false`, `"status":"Revoked"`)
		b.session(t, member.ID)
		wantBody(t, b.get(t, profileAPI), `"hasPassword":false`, member.Email)
	})
}

func TestProfileSPANativeForms(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		u := f.setupAdmin(t)
		b := profileBrowser(f)
		b.session(t, u.ID)
		wantRedirect(t, b.post(t, "/settings/posts", url.Values{"default_visibility": {"link"}}), "/settings?notice=posts-saved")
		wantBody(t, b.get(t, profileAPI+"?notice=posts-saved"), `"defaultVisibility":"link"`, `"value":"link"`)
		wantNoBody(t, b.get(t, profileAPI+"?notice=untrusted"), "untrusted")
		res := b.post(t, "/settings/personas", url.Values{"handle": {"bad handle"}, "name": {"Retain this name"}})
		wantStatus(t, res, http.StatusUnprocessableEntity)
		wantBody(t, res, `"path":"/settings/personas"`, `"name":"Retain this name"`)
		res = b.post(t, "/settings/password", url.Values{"current_password": {"wrong-secret"}, "new_password": {"different-secret"}})
		wantStatus(t, res, http.StatusUnprocessableEntity)
		wantNoBody(t, res, "wrong-secret", "different-secret")
	})
}

func TestProfileSPALocal(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		u := env.Owner(t, "owner", "Owner")
		env.Persona(t, u.ID, "mine", "My voice")
		for _, cli := range []string{"arto", "arto-dev"} {
			mux := http.NewServeMux()
			account.RegisterLocal(mux, account.Options{CLI: cli, Posts: env.Posts}, nil)
			get := func(path string, owner bool) response {
				req := httptest.NewRequest(http.MethodGet, profileAPI+path, nil)
				if owner {
					req = req.WithContext(authn.WithLocalOwner(req.Context(), u, identity.Membership{Team: identity.Team{ID: env.Team()}}))
				}
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				res := rec.Result()
				res.Request = req
				return response{Response: res, body: rec.Body.String()}
			}
			wantStatus(t, get("/agents", false), http.StatusNotFound)
			wantStatus(t, get("/connections", true), http.StatusNotFound)
			wantStatus(t, get("", true), http.StatusNotFound)
			wantBody(t, get("/personas/mine", true), "My voice")
			res := get("/agents", true)
			wantStatus(t, res, http.StatusOK)
			var data struct {
				CLI, SkillCommand, Instructions string
				Commands                        []agentsetup.Command
			}
			if err := json.Unmarshal([]byte(res.body), &data); err != nil {
				t.Fatal(err)
			}
			if data.CLI != cli || data.Instructions != agentsetup.LocalSnippet(cli) || len(data.Commands) == 0 || data.Commands[0] != agentsetup.LocalMCPCommands(cli)[0] || (data.SkillCommand != "") != (cli == agentsetup.StableCLI) {
				t.Errorf("wrong setup for %s", cli)
			}
		}
	})
}
