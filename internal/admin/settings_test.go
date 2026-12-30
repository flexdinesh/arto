package admin_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
)

func wantSettings(t *testing.T, f *fixture, want identity.Settings) {
	t.Helper()
	got, err := f.identity.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("settings = %+v, want %+v", got, want)
	}
}

// TestUpdateSettings: saving persists exactly the checked boxes. Who may
// save is TestMembersGetNotFound, TestAnonymousRedirects, TestCrossSiteRefused.
func TestUpdateSettings(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		wantRedirect(t, f.post(t, "/admin/settings", url.Values{}), "/admin/settings")
		wantSettings(t, f, identity.Settings{})

		wantRedirect(t, f.post(t, "/admin/settings", url.Values{"password_signup": {"on"}}), "/admin/settings")
		wantSettings(t, f, identity.Settings{PasswordSignup: true})

		// Any other value is not a checked box.
		wantRedirect(t, f.post(t, "/admin/settings", url.Values{"password_signup": {"true"}}), "/admin/settings")
		wantSettings(t, f, identity.Settings{})
	})
}
