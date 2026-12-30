package app

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
)

func TestReactDeployed(t *testing.T) {
	t.Parallel()
	cfg := deployedConfigOn(t, "127.0.0.1:0", sqliteData(t), "http://localhost", "test")
	a, err := New(t.Context(), cfg, "pilot", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	kit := deployedKit(t, cfg.Storage.Data, a.backends, testkit.Options{Start: time.Now()})
	user := kit.Admin(t, "admin@example.com", "Admin")
	req := httptest.NewRequest(http.MethodGet, "http://localhost/", nil)
	req.AddCookie(&http.Cookie{Name: "arto_session", Value: kit.Session(t, user.ID)})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, `id="root"`) || !strings.Contains(body, `data-build="`+ui.BuildID("pilot")+`"`) {
		t.Fatalf("expected signed-in React library with server build, got %d %.300s", w.Code, body)
	}
	token := kit.Session(t, user.ID)
	for _, page := range []string{"/settings", "/settings/personas", "/settings/connections", "/settings/notifications", "/admin", "/admin/users", "/admin/invites", "/admin/settings"} {
		checkSection(t, a.Handler(), page, token)
	}
	for _, page := range []string{"/login", "/signup", "/setup", "/set-password"} {
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost"+page, nil))
		if strings.Contains(w.Body.String(), `id="root"`) {
			t.Errorf("unexpected React document for %s", page)
		}
	}
}

func TestReactLocal(t *testing.T) {
	t.Parallel()
	cfg := localConfig(filepath.Join(t.TempDir(), "data", "arto.db"))
	h, closeDB, err := OpenLocal(t.Context(), cfg, LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDB)
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, w.Code)
		}
		return w.Body.String()
	}
	body := get("/")
	if !strings.Contains(body, `id="root"`) || strings.Contains(body, "data-signed-in") || strings.Contains(body, "manifest.webmanifest") {
		t.Error("expected a local React document without deployed PWA features")
	}
	if !strings.Contains(get("/_/api/v1/session"), `"local":true`) {
		t.Error("expected the local owner session")
	}
	for _, page := range []string{"/settings", "/settings/personas", "/settings/notifications", "/settings/agents"} {
		checkSection(t, h, page, "")
	}
}

func checkSection(t *testing.T, h http.Handler, path, token string) {
	t.Helper()
	get := func(path, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "arto_session", Value: token})
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	document := get(path, "")
	body := document.Body.String()
	csp := document.Header().Get("Content-Security-Policy")
	if document.Code != 200 || !strings.Contains(body, `id="root"`) || !strings.Contains(body, "data-section") ||
		strings.Contains(body, "data-component-runtime") || strings.Contains(body, "data-signed-in") != (token != "") ||
		strings.Contains(body, "manifest.webmanifest") != (token != "") || !strings.Contains(csp, "style-src 'self'") ||
		strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Errorf("expected strict React document at %s, got %d, CSP %q", path, document.Code, csp)
	}
	if token == "" && path == "/settings" {
		return
	} // Local appearance needs only the session.
	for _, tc := range []struct {
		origin string
		status int
	}{{"", 200}, {"https://elsewhere.example", 403}} {
		w := get("/_/api/v1"+path, tc.origin)
		if w.Code != tc.status || !json.Valid(w.Body.Bytes()) || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Errorf("expected private JSON %d at %s, got %d", tc.status, path, w.Code)
		}
	}
}
