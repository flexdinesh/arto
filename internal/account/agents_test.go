package account_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/account"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/ui"
)

// /settings/agents answers only the local owner and does not exist deployed.
func TestAgentsPageGating(t *testing.T) {
	t.Parallel()
	get := func(owner bool) int {
		mux := http.NewServeMux()
		account.RegisterLocal(mux, account.Options{Site: ui.Site{Name: "arto", BaseURL: "http://localhost"}, CLI: "arto"}, nil)
		req := httptest.NewRequest(http.MethodGet, "/settings/agents", nil)
		if owner {
			req = req.WithContext(authn.WithLocalOwner(req.Context(), identity.User{ID: "owner"}, identity.Membership{Team: identity.Team{ID: store.DefaultTeamID}, Role: identity.TeamAdmin}))
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if owner {
			if !strings.Contains(rec.Body.String(), `id="root"`) {
				t.Error("expected the app document")
			}
		}
		return rec.Code
	}
	if code := get(true); code != http.StatusOK {
		t.Fatalf("local owner: status = %d, want 200", code)
	}
	if code := get(false); code != http.StatusNotFound {
		t.Fatalf("without the owner: status = %d, want 404", code)
	}
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		f.setupAdmin(t)
		b := f.browser()
		b.login(t, adminEmail, adminPass)
		wantStatus(t, b.get(t, "/settings/connections"), http.StatusOK)
		wantStatus(t, b.get(t, "/settings/agents"), http.StatusNotFound)
	})
}
