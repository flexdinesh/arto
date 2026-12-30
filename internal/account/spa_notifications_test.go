package account_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/account"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/desktopnotify"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/localnotify"
	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/testkit"
)

const notificationSettingsAPI = "/_/api/v1/settings/notifications"

func TestSPANotificationDevices(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		member := f.member(t, admin)
		otherSession := f.device(t, admin.ID, fcm+"laptop", "Firefox")
		foreign := f.device(t, member.ID, fcm+"foreign", "Safari")

		auth := authn.New(f.id, authn.Options{})
		mux := http.NewServeMux()
		account.New(account.Options{
			Identity: f.id, Auth: auth, Posts: f.posts, Notify: f.env.Notify,
			Onboarding: onboarding.New(f.id, f.posts), PushPublicKey: "test-public-key",
		}).Register(mux)
		f.handler = auth.Middleware(mux)
		b := f.browser()
		wantStatus(t, b.get(t, notificationSettingsAPI), http.StatusUnauthorized)
		b.session(t, admin.ID)
		wantStatus(t, b.postJSON(t, "/settings/notifications/subscription", pushSubscription(t, fcm+"phone"), nil), http.StatusNoContent)
		res := b.get(t, notificationSettingsAPI+"?user_id="+member.ID)
		wantStatus(t, res, http.StatusOK)
		var data struct {
			Mode, PublicKey string
			Devices         []struct {
				ID      string
				Current bool
			}
		}
		if err := json.Unmarshal([]byte(res.body), &data); err != nil {
			t.Fatal(err)
		}
		if data.Mode != "push" || data.PublicKey != "test-public-key" || len(data.Devices) != 2 ||
			!data.Devices[0].Current || data.Devices[1].Current || data.Devices[1].ID != otherSession.ID ||
			strings.Contains(res.body, foreign.ID) || strings.Contains(res.body, fcm) || strings.Contains(res.body, "p256dh") {
			t.Fatalf("unexpected notification settings: %s", res.body)
		}
	})
}

type notificationDesktop struct {
	desktopnotify.Backend
}

func (notificationDesktop) Permission(context.Context) (desktopnotify.Permission, error) {
	return desktopnotify.Prompt, nil
}

func TestSPADesktopNotifications(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, e *testkit.Env) {
		owner := e.LocalOwner(t, "owner", "Owner")
		native := localnotify.New(t.Context(), notify.NewNative(e.DB, notify.NativeOptions{}), notificationDesktop{}, nil)
		t.Cleanup(native.Close)
		for _, tc := range []struct {
			backend            *localnotify.Service
			desktop, available bool
		}{
			{nil, true, false},
			{native, false, false},
			{native, true, true},
		} {
			mux := http.NewServeMux()
			account.RegisterLocal(mux, account.Options{Posts: e.Posts}, tc.backend)
			req := httptest.NewRequest(http.MethodGet, notificationSettingsAPI, nil)
			req = req.WithContext(authn.WithLocalOwner(req.Context(), owner, identity.Membership{Team: identity.Team{ID: e.Team()}}))
			if tc.desktop {
				req.Header.Set(localservice.DesktopHeader, "1")
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			var state struct {
				Mode                                   string
				Available, Enable, Disable, CheckAgain bool
			}
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &state) != nil ||
				state.Mode != "local" || state.Available != tc.available || state.Enable != tc.available ||
				state.Disable || state.CheckAgain || strings.Contains(w.Body.String(), "publicKey") {
				t.Fatalf("desktop=%v backend=%v: %d %s", tc.desktop, tc.backend != nil, w.Code, w.Body)
			}
		}
	})
}
