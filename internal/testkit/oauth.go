package testkit

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// OAuthAccess completes a real public-client OAuth flow with the signed-in
// browser, approving in the user's only team. The browser must return
// redirects to the caller.
func OAuthAccess(t testing.TB, base string, browser *http.Client) string {
	t.Helper()
	const (
		redirect     = "http://127.0.0.1:49321/callback"
		registration = `{"client_name":"Test agent","redirect_uris":["http://127.0.0.1/callback"],"grant_types":["authorization_code","refresh_token"],"token_endpoint_auth_method":"none"}`
	)
	res, err := browser.Post(base+"/oauth/register", "application/json", strings.NewReader(registration))
	if err != nil {
		t.Fatal(err)
	}
	var client struct {
		ID string `json:"client_id"`
	}
	err = json.NewDecoder(res.Body).Decode(&client)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusCreated || client.ID == "" {
		t.Fatalf("OAuth registration: %d, %v", res.StatusCode, err)
	}

	verifier, state := rand.Text()+rand.Text(), rand.Text()
	challenge := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id": {client.ID}, "redirect_uri": {redirect}, "response_type": {"code"},
		"state": {state}, "scope": {"mcp offline_access"}, "resource": {base + "/mcp"},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	res, err = browser.Get(base + "/oauth/authorize?" + query.Encode())
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("OAuth consent page: %d, %v", res.StatusCode, err)
	}
	form := url.Values{"decision": {"allow"}}
	for _, name := range []string{"request", "nonce"} {
		match := regexp.MustCompile(`name="` + name + `" value="([^"]+)"`).FindSubmatch(body)
		if match == nil {
			t.Fatalf("missing OAuth consent field %q", name)
		}
		form.Set(name, html.UnescapeString(string(match[1])))
	}
	// One team: its id is a hidden field (a select with several).
	if match := regexp.MustCompile(`type="hidden" name="team" value="([^"]+)"`).FindSubmatch(body); match != nil {
		form.Set("team", html.UnescapeString(string(match[1])))
	}
	res, err = browser.PostForm(base+"/oauth/authorize", form)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	callback, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse OAuth callback: %v", err)
	}
	code := callback.Query().Get("code")
	if code == "" || callback.Query().Get("state") != state {
		t.Fatal("OAuth approval did not return a code and the original state")
	}

	res, err = browser.PostForm(base+"/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "client_id": {client.ID}, "code": {code},
		"code_verifier": {verifier}, "redirect_uri": {redirect}, "resource": {base + "/mcp"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var token struct {
		Access string `json:"access_token"`
	}
	err = json.NewDecoder(res.Body).Decode(&token)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK || token.Access == "" {
		t.Fatalf("OAuth token exchange: %d, %v", res.StatusCode, err)
	}
	return token.Access
}
