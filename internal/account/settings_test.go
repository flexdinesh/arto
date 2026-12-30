package account_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

func personaHandles(t *testing.T, f *fixture, ownerID string) []string {
	t.Helper()
	list, err := f.posts.Personas(context.Background(), ownerID, true)
	if err != nil {
		t.Fatalf("Personas: %v", err)
	}
	var out []string
	for _, p := range list {
		out = append(out, p.Handle)
	}
	return out
}

func TestPersonalAccessTokenRoutesRemoved(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		f.setupAdmin(t)
		b := f.browser()
		b.login(t, adminEmail, adminPass)

		wantNoBody(t, b.get(t, "/settings"), "/settings/tokens")
		wantStatus(t, b.get(t, "/settings/tokens"), http.StatusNotFound)
		wantStatus(t, b.post(t, "/settings/tokens", url.Values{"name": {"Laptop"}, "expires": {"30"}}), http.StatusNotFound)
		wantStatus(t, b.post(t, "/settings/tokens/legacy/revoke", nil), http.StatusNotFound)
	})
}
