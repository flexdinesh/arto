package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const artifactTestSource = `<!doctype html><html lang="en"><head><title>Custom artifact</title><style>body{background:rebeccapurple}</style></head><body><main id="work">Initial view</main><script>document.getElementById("work").textContent="Working";</script></body></html>`

func TestArtifactResponseKeepsCodeIsolatedEvenOnDirectVisit(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest(http.MethodGet, "https://blog.example/_/artifacts/one", nil)
	w := httptest.NewRecorder()
	w.Header().Set("Content-Security-Policy", "default-src 'self'")
	w.Header().Set("X-Frame-Options", "DENY")
	if err := RenderArtifact(w, r, artifactTestSource); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"Content-Type": "text/html; charset=utf-8", "Cache-Control": "private, no-store",
		"Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff",
		"X-Robots-Tag": "noindex", "X-Frame-Options": "SAMEORIGIN",
	} {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	policy := w.Header().Get("Content-Security-Policy")
	for _, directive := range []string{
		"default-src 'none'", "script-src 'unsafe-inline' https: blob:", "connect-src https:",
		"frame-src 'none'", "worker-src 'none'", "object-src 'none'", "base-uri 'none'",
		"form-action 'none'", "frame-ancestors 'self'", "sandbox allow-scripts",
	} {
		if !strings.Contains(policy, directive) {
			t.Errorf("missing CSP directive %q: %s", directive, policy)
		}
	}
	for _, authority := range []string{"allow-same-origin", "allow-downloads", "allow-popups", "allow-top-navigation", "unsafe-eval"} {
		if strings.Contains(policy, authority) {
			t.Errorf("unexpected CSP authority %q", authority)
		}
	}
	for _, denied := range []string{"camera=()", "microphone=()", "geolocation=()", "clipboard-read=()", "clipboard-write=()"} {
		if !strings.Contains(w.Header().Get("Permissions-Policy"), denied) {
			t.Errorf("missing permissions denial %s", denied)
		}
	}
	body := w.Body.String()
	for _, keep := range []string{"Initial view", `document.getElementById("work").textContent="Working";`, "body{background:rebeccapurple}", "arto:artifact:init"} {
		if !strings.Contains(body, keep) {
			t.Errorf("artifact lost authored content or bootstrap %q", keep)
		}
	}
	if strings.Contains(body, ".artifact-layout") || strings.Contains(body, "data:font/woff2") || strings.Contains(body, "--graphite-") {
		t.Error("custom artifact acquired opt-in kit styles or fonts")
	}
	if strings.Index(body, "arto:artifact:init") > strings.Index(body, "document.getElementById(\"work\")") {
		t.Error("environment bootstrap must precede authored scripts")
	}
}

func TestArtifactKitIsOptInAndUsesCurrentTokens(t *testing.T) {
	t.Parallel()
	source := strings.Replace(artifactTestSource, `<html lang="en">`, `<html lang="en" data-arto-kit="v1">`, 1)
	w := httptest.NewRecorder()
	if err := RenderArtifact(w, httptest.NewRequest(http.MethodGet, "https://blog.example/_/artifacts/one", nil), source); err != nil {
		t.Fatal(err)
	}
	body := w.Body.String()
	for _, want := range []string{".artifact-layout", ".artifact-button--primary", "data:font/woff2;base64,", `font-family:"Geist"`, "--color-surface:", "--spacing-4:", "@media (prefers-reduced-motion: reduce)"} {
		if !strings.Contains(body, want) {
			t.Errorf("kit response missing %q", want)
		}
	}
	if strings.Contains(body, "@theme static {") || strings.Contains(body, "--*: initial;") {
		t.Error("Tailwind-only token declarations leaked into browser CSS")
	}
	if strings.Index(body, ".artifact-layout") > strings.Index(body, "body{background:rebeccapurple}") {
		t.Error("custom CSS must come after the kit so authors can override it")
	}
}

func TestArtifactRenderFailureWritesNothing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		source string
		cancel bool
	}{
		{"unknown kit", strings.Replace(artifactTestSource, `<html lang="en">`, `<html data-arto-kit="v2">`, 1), false},
		{"cancelled request", artifactTestSource, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "https://blog.example/_/artifacts/one", nil)
			if tc.cancel {
				ctx, cancel := context.WithCancel(r.Context())
				cancel()
				r = r.WithContext(ctx)
			}
			w := httptest.NewRecorder()
			if err := RenderArtifact(w, r, tc.source); err == nil {
				t.Fatal("expected render error")
			}
			if w.Body.Len() != 0 || len(w.Header()) != 0 {
				t.Error("failed preparation wrote a partial artifact response")
			}
		})
	}
}

func TestArtifactHeadDoesNotWriteSource(t *testing.T) {
	t.Parallel()
	w := httptest.NewRecorder()
	if err := RenderArtifact(w, httptest.NewRequest(http.MethodHead, "https://blog.example/_/artifacts/one", nil), artifactTestSource); err != nil {
		t.Fatal(err)
	}
	if w.Body.Len() != 0 || w.Header().Get("Content-Security-Policy") != artifactCSP {
		t.Error("HEAD must apply the document policy without writing source")
	}
}
