package e2e

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func verifyDeployedAccounts(t *testing.T, first, replica *process, admin *http.Client, adminAccess string) {
	t.Helper()
	const (
		email       = "editor@example.com"
		dashboard   = "/p/dashboard--dashboard"
		document    = "/_/artifacts/dashboard"
		memberTitle = "Member private report"
	)
	anon := browser(t)
	member := signUp(t, first, admin, email, "Editor", "staple paper clip")
	reactDocument(t, admin, replica.base+"/admin")
	reactDocument(t, member, replica.base+"/settings")
	expect(t, member, replica.base+api+"/admin", http.StatusNotFound)
	expect(t, member, replica.base+"/admin", http.StatusNotFound)
	expect(t, member, replica.base+dashboard, http.StatusNotFound)
	expect(t, member, replica.base+document, http.StatusNotFound)

	grant := issueDeployedOAuth(t, first, replica, member, email)
	access := grant.refreshOn(t, replica, first.base)
	oauth := connectDeployedMCP(t, replica, access)
	defer oauth.Close()
	adminMCP := connectDeployedMCP(t, replica, adminAccess)
	defer adminMCP.Close()

	created, err := oauth.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_artifact", Arguments: map[string]string{
		"persona": "editor", "title": memberTitle, "body_markdown": "Only the member can read this.", "visibility": "private",
	}})
	if err != nil || created.IsError {
		t.Fatalf("create member post over OAuth: %v %+v", err, created)
	}
	raw, err := json.Marshal(created.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var memberPost struct{ ID, Slug string }
	if err := json.Unmarshal(raw, &memberPost); err != nil || memberPost.ID == "" || memberPost.Slug == "" {
		t.Fatalf("created member post = %s, err = %v", raw, err)
	}
	memberPath := "/p/" + memberPost.Slug + "--" + memberPost.ID
	reactDocument(t, member, first.base+memberPath)
	var artifact struct{ Title, BodyHTML string }
	readAPI(t, member, first.base+api+"/artifacts/"+memberPost.ID, &artifact)
	if artifact.Title != memberTitle || !strings.Contains(artifact.BodyHTML, "Only the member can read this.") {
		t.Error("member's browser could not read the post created with their OAuth credential")
	}
	expect(t, admin, first.base+memberPath, http.StatusNotFound)
	expect(t, admin, first.base+api+"/artifacts/"+memberPost.ID, http.StatusNotFound)
	expect(t, anon, replica.base+memberPath, http.StatusSeeOther)
	expectMCPPostNotFound(t, adminMCP, memberPost.ID)
	expectMCPPostNotFound(t, oauth, "dashboard")

	post(t, admin, first.base+"/p/dashboard/visibility", url.Values{
		"visibility": {"link"},
	}).wantRedirect(t, "make the dashboard a link", dashboard)
	expect(t, anon, replica.base+dashboard, http.StatusOK)
	if body := expect(t, anon, replica.base+document, http.StatusOK); !strings.Contains(body, "Original dashboard") {
		t.Error("link artifact document lost its original content")
	}
	expect(t, member, replica.base+dashboard, http.StatusOK)
	expectMCPPostNotFound(t, oauth, "dashboard")
}

type deployedOAuthGrant struct {
	Client  string
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
}

func issueDeployedOAuth(t *testing.T, first, replica *process, member *http.Client, email string) deployedOAuthGrant {
	t.Helper()
	return issueTeamOAuth(t, first, replica, member, email, "")
}

// issueTeamOAuth is issueDeployedOAuth for a member of several teams: the
// consent picks the team named teamName. "" takes the one team the consent
// names for a member of a single team.
func issueTeamOAuth(t *testing.T, first, replica *process, member *http.Client, email, teamName string) deployedOAuthGrant {
	t.Helper()
	const callback = "http://127.0.0.1:48321/callback"
	req, err := http.NewRequest(http.MethodPost, first.base+"/oauth/register", strings.NewReader(
		`{"client_name":"E2E coding agent","redirect_uris":["http://127.0.0.1/callback"],"grant_types":["authorization_code","refresh_token"],"token_endpoint_auth_method":"none"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	registration := do(t, browser(t), req)
	registration.wantStatus(t, "OAuth client registration", http.StatusCreated)
	var client struct {
		ID string `json:"client_id"`
	}
	if err := json.Unmarshal([]byte(registration.body), &client); err != nil || client.ID == "" {
		t.Fatalf("OAuth registration returned no client ID: %v", err)
	}

	state, verifier := rand.Text(), rand.Text()+rand.Text()
	challenge := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id": {client.ID}, "redirect_uri": {callback}, "response_type": {"code"},
		"scope": {"mcp offline_access"}, "state": {state}, "resource": {first.base + "/mcp"},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	consent := expect(t, member, first.base+"/oauth/authorize?"+query.Encode(), http.StatusOK)
	if !strings.Contains(consent, email) {
		t.Fatal("OAuth consent did not identify the signed-in account")
	}
	form := url.Values{"decision": {"allow"}}
	fields := []string{"request", "nonce"}
	if teamName == "" {
		fields = append(fields, "team")
	} else {
		match := regexp.MustCompile(`<option value="([^"]+)"[^>]*>` + regexp.QuoteMeta(html.EscapeString(teamName)) + `</option>`).FindStringSubmatch(consent)
		if match == nil {
			t.Fatalf("OAuth consent offers no team %q:\n%s", teamName, consent)
		}
		form.Set("team", html.UnescapeString(match[1]))
	}
	for _, name := range fields {
		match := regexp.MustCompile(`name="` + name + `" value="([^"]+)"`).FindStringSubmatch(consent)
		if match == nil {
			t.Fatalf("missing OAuth consent field %q", name)
		}
		form.Set(name, html.UnescapeString(match[1]))
	}
	redirect := post(t, member, replica.base+"/oauth/authorize", form)
	if redirect.status != http.StatusSeeOther && redirect.status != http.StatusFound {
		t.Fatalf("OAuth consent = %d:\n%s", redirect.status, redirect.body)
	}
	location, err := url.Parse(redirect.location)
	if err != nil {
		t.Fatal(err)
	}
	params := location.Query()
	location.RawQuery = ""
	if location.String() != callback || params.Get("state") != state || params.Get("code") == "" {
		t.Fatal("OAuth consent did not return a code to the registered callback with the original state")
	}
	return exchangeDeployedOAuth(t, first, client.ID, url.Values{
		"grant_type": {"authorization_code"}, "code": {params.Get("code")}, "code_verifier": {verifier},
		"redirect_uri": {callback}, "resource": {first.base + "/mcp"},
	})
}

func exchangeDeployedOAuth(t *testing.T, p *process, client string, form url.Values) deployedOAuthGrant {
	t.Helper()
	form.Set("client_id", client)
	response := post(t, browser(t), p.base+"/oauth/token", form)
	response.wantStatus(t, "OAuth token exchange", http.StatusOK)
	grant := deployedOAuthGrant{Client: client}
	if err := json.Unmarshal([]byte(response.body), &grant); err != nil || grant.Access == "" || grant.Refresh == "" {
		t.Fatalf("OAuth exchange did not return both credentials: %v", err)
	}
	return grant
}

func (g deployedOAuthGrant) refreshOn(t *testing.T, p *process, issuer string) string {
	t.Helper()
	next := exchangeDeployedOAuth(t, p, g.Client, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {g.Refresh}, "resource": {issuer + "/mcp"},
	})
	if next.Access == g.Access || next.Refresh == g.Refresh {
		t.Fatal("OAuth refresh did not rotate both credentials")
	}
	return next.Access
}

func connectDeployedMCP(t *testing.T, p *process, token string) *mcp.ClientSession {
	t.Helper()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "v0"}, nil).
		Connect(t.Context(), &mcp.StreamableClientTransport{
			Endpoint:   p.base + "/mcp",
			MaxRetries: -1,
			HTTPClient: &http.Client{Transport: bearer{token: token, next: http.DefaultTransport}},
		}, nil)
	if err != nil {
		t.Fatalf("authenticated MCP connection: %v", err)
	}
	return session
}

func expectMCPPostNotFound(t *testing.T, session *mcp.ClientSession, id string) {
	t.Helper()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_artifact", Arguments: map[string]string{"id": id}})
	if err != nil || !res.IsError {
		t.Fatalf("get inaccessible MCP post %q = %+v, err = %v", id, res, err)
	}
	if len(res.Content) == 1 {
		if message, ok := res.Content[0].(*mcp.TextContent); ok && strings.Contains(message.Text, "not found") {
			return
		}
	}
	t.Fatalf("get inaccessible MCP post %q did not return not found: %+v", id, res.Content)
}
