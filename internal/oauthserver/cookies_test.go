package oauthserver

import (
	"bytes"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/flexdinesh/arto/internal/ui"
)

func TestWorktreeOAuthBrowserBindings(t *testing.T) {
	t.Parallel()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	first := &Handler{site: ui.Site{BaseURL: "http://localhost:8090"}, cookieNamespace: "tree-a"}
	second := &Handler{site: ui.Site{BaseURL: "http://localhost:8091"}, cookieNamespace: "tree-b"}
	binding := func(h *Handler, create bool) []byte {
		t.Helper()
		u, err := url.Parse(h.site.BaseURL)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, u.String(), nil)
		for _, cookie := range jar.Cookies(u) {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		value := h.browser(w, r, create)
		jar.SetCookies(u, w.Result().Cookies())
		return value
	}
	a := binding(first, true)
	if got := binding(second, false); got != nil {
		t.Fatal("second instance accepted first instance's browser binding")
	}
	b := binding(second, true)
	if bytes.Equal(a, b) {
		t.Fatal("instances share browser binding")
	}
	if !bytes.Equal(binding(first, false), a) || !bytes.Equal(binding(second, false), b) {
		t.Fatal("starting another instance's flow replaced a browser binding")
	}
}
