package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
)

// TestUsersList: every account is listed.
func TestUsersList(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		f.member(t, "mia@example.com", "Mia")
		r := f.get(t, apiPrefix+"/admin/users")
		wantStatus(t, r, http.StatusOK)
		wantContains(t, r.body, "root@example.com", `"displayName":"Mia"`, "mia@example.com")
	})
}

// TestMakeAndRemoveAdmin: a promoted user's existing session opens Admin at
// once; TestDemotedAdminLosesAccess covers the way back.
func TestMakeAndRemoveAdmin(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		m := f.member(t, "mia@example.com", "Mia Member")
		miaCookie := &http.Cookie{Name: sessionCookie, Value: f.env.Session(t, m.ID)}
		rootCookie := f.cookies[sessionCookie]

		wantRedirect(t, f.post(t, "/admin/users/"+m.ID+"/make-admin", nil), "/admin/users")
		if u, _ := f.identity.User(ctx, m.ID); !u.IsAdmin() {
			t.Fatalf("not promoted: %+v", u)
		}
		f.cookies[sessionCookie] = miaCookie
		wantStatus(t, f.get(t, "/admin"), http.StatusOK)
		f.cookies[sessionCookie] = rootCookie

		wantRedirect(t, f.post(t, "/admin/users/"+m.ID+"/remove-admin", nil), "/admin/users")
		if u, _ := f.identity.User(ctx, m.ID); u.IsAdmin() {
			t.Fatalf("not demoted: %+v", u)
		}
		for _, path := range []string{"/admin/users/zzzzzzzzzzzz/make-admin", "/admin/users/BAD!/make-admin"} {
			wantStatus(t, f.post(t, path, nil), http.StatusNotFound)
		}
	})
}

// TestDisableAndEnableUser: disabling signs the user out everywhere.
func TestDisableAndEnableUser(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		m := f.member(t, "mia@example.com", "Mia Member")
		s, err := f.identity.StartSession(ctx, m.ID, "phone")
		if err != nil {
			t.Fatal(err)
		}

		wantRedirect(t, f.post(t, "/admin/users/"+m.ID+"/disable", nil), "/admin/users")
		if _, err := f.identity.Authenticate(ctx, s.Token); !errors.Is(err, identity.ErrNotFound) {
			t.Errorf("Authenticate after disable: err = %v, want ErrNotFound", err)
		}
		wantRedirect(t, f.post(t, "/admin/users/"+m.ID+"/enable", nil), "/admin/users")
		if u, err := f.identity.User(ctx, m.ID); err != nil || u.Disabled {
			t.Fatalf("after enable: %+v, %v", u, err)
		}
		wantStatus(t, f.post(t, "/admin/users/zzzzzzzzzzzz/disable", nil), http.StatusNotFound)
	})
}

var formResponseRe = regexp.MustCompile(`id="form-response">(.+?)</script>`)

// formResponse is what the page answers to a post that did not redirect.
func formResponse(t *testing.T, body string) ui.FormResponse {
	t.Helper()
	m := formResponseRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no form response in the page:\n%s", body)
	}
	var out ui.FormResponse
	if err := json.Unmarshal([]byte(m[1]), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// shownLink returns the one-time link in r and its token.
func shownLink(t *testing.T, body, prefix string) (link ui.IssuedLink, token string) {
	t.Helper()
	res := formResponse(t, body)
	if res.Link == nil {
		t.Fatalf("no link in %+v", res)
	}
	token, ok := strings.CutPrefix(res.Link.URL, baseURL+prefix)
	if !ok || token == "" {
		t.Fatalf("link = %q", res.Link.URL)
	}
	return *res.Link, token
}

func wantNoTokenOutsideBody(t *testing.T, r response, token string) {
	t.Helper()
	if strings.Contains(r.Header().Get("Location"), token) {
		t.Error("token in Location")
	}
	for _, c := range r.Result().Cookies() {
		if strings.Contains(c.Value, token) {
			t.Errorf("token in cookie %s", c.Name)
		}
	}
}

// TestInvites: with [teams] off an invite link joins the installation
// team, is shown once (uncached, never in a header, cookie or the list),
// always makes a member whatever the form says, and stops working when
// revoked. Email rules are identity's. With [teams] on every invite path is
// the admin 404.
func TestInvites(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		ctx := context.Background()

		r := f.post(t, "/admin/invites", url.Values{"email": {"New@Example.com"}})
		wantStatus(t, r, http.StatusOK)
		if cc := r.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q", cc)
		}
		_, token := shownLink(t, r.body, "/join/")
		wantNoTokenOutsideBody(t, r, token)
		view, err := f.identity.TeamInviteByToken(ctx, token)
		if err != nil || view.Email != "new@example.com" || view.TeamID != f.env.InstallationTeam(t).ID || view.Role != identity.TeamMember {
			t.Fatalf("TeamInviteByToken(shown token) = %+v, %v", view, err)
		}

		// A role in the form (an old page, a forged post) is ignored.
		r = f.post(t, "/admin/invites", url.Values{"email": {"boss@example.com"}, "role": {"admin"}})
		wantStatus(t, r, http.StatusOK)
		_, bossToken := shownLink(t, r.body, "/join/")
		boss, err := f.identity.Signup(ctx, identity.SignupInput{TeamInvite: bossToken, Google: testkit.Google("boss@example.com", "Boss")})
		if err != nil {
			t.Fatal(err)
		}
		if m, err := f.identity.MembershipByTeam(ctx, boss.ID, view.TeamID); boss.IsAdmin() || err != nil || m.IsAdmin() {
			t.Errorf("invite with role=admin made an admin: %+v, %+v, %v", boss, m, err)
		}
		r = f.post(t, "/admin/invites", url.Values{"email": {"boss@example.com"}})
		wantStatus(t, r, http.StatusUnprocessableEntity)
		wantNotContains(t, r.body, "/join/")

		r = f.get(t, apiPrefix+"/admin/invites")
		wantContains(t, r.body, "new@example.com", "boss@example.com")
		wantNotContains(t, r.body, token)

		invs, err := f.identity.InstallationInvites(ctx, f.admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		var id string
		for _, inv := range invs {
			if inv.Email == "new@example.com" {
				id = inv.ID
			}
		}
		wantRedirect(t, f.post(t, "/admin/invites/"+id+"/revoke", nil), "/admin/invites")
		if _, err := f.identity.TeamInviteByToken(ctx, token); !errors.Is(err, identity.ErrInviteInvalid) {
			t.Errorf("revoked invite still valid: %v", err)
		}
		wantStatus(t, f.post(t, "/admin/invites/zzzzzzzzzzzz/revoke", nil), http.StatusNotFound)
	})
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		wantStatus(t, f.get(t, "/admin/invites"), http.StatusNotFound)
		r := f.post(t, "/admin/invites", url.Values{"email": {"new@example.com"}})
		wantStatus(t, r, http.StatusNotFound)
		wantNotContains(t, r.body, "/join/")
		if n := countInvites(t, f); n != 0 {
			t.Errorf("teams on: %d invitations made", n)
		}
	})
}

// TestPasswordLink: an admin makes a one-time set-password link for another
// user; it is shown once, never outside the body, and not for a disabled
// user. Single use and replacement are identity's (TestPasswordResetLink).
func TestPasswordLink(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		m := f.member(t, "mia@example.com", `<i>Mia</i>`)

		r := f.post(t, "/admin/users/"+m.ID+"/password-link", nil)
		wantStatus(t, r, http.StatusOK)
		link, token := shownLink(t, r.body, "/set-password?token=")
		if link.Name != `<i>Mia</i>` {
			t.Errorf("link is for %q", link.Name)
		}
		wantNotContains(t, r.body, "<i>Mia</i>")
		wantNoTokenOutsideBody(t, r, token)
		if u, err := f.identity.PasswordLink(ctx, token); err != nil || u.ID != m.ID {
			t.Fatalf("PasswordLink(shown token) = %+v, %v", u, err)
		}

		if err := f.identity.SetDisabled(ctx, f.admin.ID, m.ID, true); err != nil {
			t.Fatal(err)
		}
		r = f.post(t, "/admin/users/"+m.ID+"/password-link", nil)
		wantStatus(t, r, http.StatusUnprocessableEntity)
		wantNotContains(t, r.body, "/set-password?token=")
		wantStatus(t, f.post(t, "/admin/users/zzzzzzzzzzzz/password-link", nil), http.StatusNotFound)
		if n := countLinks(t, f); n != 1 {
			t.Errorf("set-password links made = %d, want 1", n)
		}
	})
}
