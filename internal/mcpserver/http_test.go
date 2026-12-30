package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/testkit"
)

const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`

// post sends a raw initialize request. Empty host or origin are left unset.
func (e *env) post(t *testing.T, authorization, host, origin string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/mcp", strings.NewReader(initBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	if host != "" {
		req.Host = host
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := e.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

func TestStreamableHTTP(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)

		if !strings.Contains(f.cs.InitializeResult().Instructions, "list_personas") {
			t.Error("instructions missing over HTTP")
		}
		p := ok[summary](t, f, "create_artifact", map[string]any{
			"persona": "release-bot", "title": "Over HTTP", "body_markdown": "Posted over streamable HTTP.",
		})
		if p.Version != 1 || p.URL != baseURL+"/p/over-http--"+p.ID {
			t.Errorf("created = %+v", p)
		}
		if got, err := f.posts.Get(context.Background(), f.actor, p.ID); err != nil || got.Persona.Handle != "release-bot" {
			t.Errorf("stored = %+v, %v", got, err)
		}
		mustContain(t, fails(t, f, "update_artifact", map[string]any{"id": p.ID, "expected_version": 7, "title": "x"}), "conflict")

		// A near-limit image (base64 > the SDK's default 4 MiB body cap) fits.
		data := storedPNG(t, 1000, 1100)
		if len(data) < 4<<20 || len(data) > media.DefaultMaxBytes {
			t.Fatalf("noise png is %d bytes", len(data))
		}
		up := ok[upload](t, f, "upload_image", map[string]any{"data_base64": base64.StdEncoding.EncodeToString(data), "alt": "Noise"})
		if up.SizeBytes != int64(len(data)) {
			t.Errorf("upload = %+v", up)
		}
	})
}

// storedPNG is a w×h PNG without compression: large bytes, cheap to make.
func storedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func noisePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.UintN(256))
	}
	return encodePNG(t, img)
}

func TestBearerTokenRequired(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		e := newEnv(t, kit, mcpserver.Options{})
		f := e.user(t, "ana", "ana")
		revoked := e.user(t, "bea", "bea")
		if err := kit.Identity.RevokeOAuthConnection(t.Context(), revoked.user, revoked.connection); err != nil {
			t.Fatal(err)
		}

		cases := []struct {
			name, authorization string
			want                int
		}{
			{"valid token", "Bearer " + f.secret, http.StatusOK},
			{"lowercase scheme", "bearer " + f.secret, http.StatusOK},
			{"no token", "", http.StatusUnauthorized},
			{"not bearer", "Basic " + base64.StdEncoding.EncodeToString([]byte("ana:pw")), http.StatusUnauthorized},
			{"malformed token", "Bearer malformed", http.StatusUnauthorized},
			{"tampered token", "Bearer " + tamper(f.secret), http.StatusUnauthorized},
			{"revoked token", "Bearer " + revoked.secret, http.StatusUnauthorized},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := e.post(t, tc.authorization, "", "")
				if res.StatusCode != tc.want {
					t.Fatalf("status = %d, want %d", res.StatusCode, tc.want)
				}
				if tc.want != http.StatusUnauthorized {
					return
				}
				want := `Bearer resource_metadata="` + e.srv.URL + `/.well-known/oauth-protected-resource/mcp", scope="mcp"`
				if got := res.Header.Get("WWW-Authenticate"); got != want {
					t.Errorf("WWW-Authenticate = %q, want %q", got, want)
				}
				body, err := io.ReadAll(res.Body)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(body), f.secret) || strings.Contains(string(body), revoked.secret) || strings.Contains(string(body), "identity:") {
					t.Errorf("401 body leaks details: %q", body)
				}
			})
		}
		// A revoked token stops working for an already connected client too.
		if err := kit.Identity.RevokeOAuthConnection(t.Context(), f.user, f.connection); err != nil {
			t.Fatal(err)
		}
		if _, err := f.cs.ListTools(context.Background(), nil); err == nil {
			t.Error("revoked token still accepted")
		}
	})
}

// tamper changes the first character of the signature.
func tamper(token string) string {
	i := strings.LastIndexByte(token, '.') + 1
	replacement := "a"
	if token[i] == 'a' {
		replacement = "b"
	}
	return token[:i] + replacement + token[i+1:]
}

func TestHostAndOriginGuard(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		e := newEnv(t, kit, mcpserver.Options{})
		f := e.user(t, "ana")
		cases := []struct {
			name, host, origin string
			want               int
		}{
			{"loopback host", "", "", http.StatusOK},
			{"public host via loopback proxy", "blog.example.com", "", http.StatusOK},
			{"public host with port", "BLOG.example.com:443", "", http.StatusOK},
			{"rebinding host", "evil.example.net", "", http.StatusForbidden},
			{"public origin", "", "https://blog.example.com", http.StatusOK},
			{"localhost origin", "", "http://localhost:6274", http.StatusOK},
			{"foreign origin", "", "https://evil.example.net", http.StatusForbidden},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if res := e.post(t, "Bearer "+f.secret, tc.host, tc.origin); res.StatusCode != tc.want {
					t.Errorf("status = %d, want %d", res.StatusCode, tc.want)
				}
			})
		}
		// The host guard runs before authentication.
		if res := e.post(t, "", "evil.example.net", ""); res.StatusCode != http.StatusForbidden {
			t.Errorf("rebinding host without token: status = %d, want 403", res.StatusCode)
		}
	})
}
