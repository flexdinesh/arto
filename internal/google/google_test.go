package google_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/google"
)

// fakeGoogle is a token and userinfo endpoint that checks the PKCE
// verifier against the challenge sent to the authorization URL.
type fakeGoogle struct {
	challenge string
	userinfo  string // JSON body
	status    int    // userinfo status
}

func (g *fakeGoogle) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if r.PostForm.Get("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge ||
			r.PostForm.Get("client_secret") != "secret" || r.PostForm.Get("redirect_uri") != "https://blog.example.com/auth/google/callback" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "token_type": "Bearer", "expires_in": 3600})
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if g.status != 0 {
			w.WriteHeader(g.status)
		}
		w.Write([]byte(g.userinfo))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func newClient(s *httptest.Server) *google.Client {
	return google.New(google.Config{
		ClientID: "cid", ClientSecret: "secret", RedirectURL: "https://blog.example.com/auth/google/callback",
		AuthURL: s.URL + "/auth", TokenURL: s.URL + "/token", UserInfoURL: s.URL + "/userinfo", HTTPClient: s.Client(),
	})
}

// start returns the challenge the authorization URL carries.
func start(t *testing.T, c *google.Client, state, verifier string) url.Values {
	t.Helper()
	u, err := url.Parse(c.AuthCodeURL(state, verifier))
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func TestAuthCodeURL(t *testing.T) {
	t.Parallel()
	g := &fakeGoogle{}
	c := newClient(g.server(t))
	q := start(t, c, "st", google.NewVerifier())
	for k, want := range map[string]string{
		"client_id": "cid", "state": "st", "response_type": "code", "code_challenge_method": "S256",
		"redirect_uri": "https://blog.example.com/auth/google/callback", "scope": "openid email profile", "prompt": "select_account",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if q.Get("code_challenge") == "" || q.Get("code_verifier") != "" {
		t.Errorf("challenge = %q, verifier leaked = %q", q.Get("code_challenge"), q.Get("code_verifier"))
	}
}

func TestExchange(t *testing.T) {
	t.Parallel()
	g := &fakeGoogle{userinfo: `{"sub":"1234","email":"Mia@Gmail.com","email_verified":true,"name":"Mia M"}`}
	c := newClient(g.server(t))
	v := google.NewVerifier()
	g.challenge = start(t, c, "st", v).Get("code_challenge")

	p, err := c.Exchange(context.Background(), "good-code", v)
	if err != nil {
		t.Fatal(err)
	}
	if p != (google.Profile{Subject: "1234", Email: "Mia@Gmail.com", EmailVerified: true, Name: "Mia M"}) {
		t.Errorf("profile = %+v", p)
	}
	// The wrong verifier or code is refused by the token endpoint.
	if _, err := c.Exchange(context.Background(), "good-code", google.NewVerifier()); err == nil {
		t.Error("wrong verifier accepted")
	}
	if _, err := c.Exchange(context.Background(), "bad-code", v); err == nil {
		t.Error("bad code accepted")
	}
}

func TestExchangeBadUserInfo(t *testing.T) {
	t.Parallel()
	for name, g := range map[string]*fakeGoogle{
		"status":     {userinfo: `{"sub":"1"}`, status: http.StatusInternalServerError},
		"no subject": {userinfo: `{"email":"a@b.c","email_verified":true}`},
		"not json":   {userinfo: `<html>`},
		"too big":    {userinfo: `{"sub":"1","name":"` + strings.Repeat("x", 70<<10) + `"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newClient(g.server(t))
			v := google.NewVerifier()
			g.challenge = start(t, c, "st", v).Get("code_challenge")
			if p, err := c.Exchange(context.Background(), "good-code", v); err == nil {
				t.Errorf("accepted: %+v", p)
			}
		})
	}
}
