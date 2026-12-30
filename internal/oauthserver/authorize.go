package oauthserver

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/ory/fosite"
)

//go:embed templates/*.html
var templates embed.FS

func consentPages() *ui.Pages {
	return ui.MustParsePages(templates, "templates", nil, "templates/layout.html")
}

const consentCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'"

func consentHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Content-Security-Policy", consentCSP)
}

// Browsers apply form-action to the entire form redirect chain. Allow only the
// origin of the already validated callback; paths and query data never enter CSP.
func consentRedirect(w http.ResponseWriter, callback *url.URL) {
	w.Header().Set("Content-Security-Policy", consentCSP+" "+callback.Scheme+"://"+callback.Host)
}

// The browser sees only this tag. Binding it to the displayed account prevents
// a form rendered for one account authorizing a later, different login.
func approvalNonce(secret, userID string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(userID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

type pendingRequest struct {
	Form  url.Values
	Nonce string
}

func (h *Handler) browserCookieName() string {
	return authn.CookieName("oauth", h.cookieNamespace, h.site.Secure())
}
func (h *Handler) browser(w http.ResponseWriter, r *http.Request, create bool) []byte {
	c, err := r.Cookie(h.browserCookieName())
	if err != nil || len(c.Value) != 43 {
		if !create {
			return nil
		}
		c = &http.Cookie{Value: randomValue()}
	}
	if create {
		// Keep the existing binding for concurrent browser requests while
		// allowing every new authorization its complete ten-minute lifetime.
		http.SetCookie(w, &http.Cookie{Name: h.browserCookieName(), Value: c.Value, Path: "/", Secure: h.site.Secure(), HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	}
	hash := sha256.Sum256([]byte(c.Value))
	return hash[:]
}

func (h *Handler) authorizationRequest(ctx context.Context, form url.Values) (fosite.AuthorizeRequester, error) {
	for _, v := range form {
		if len(v) != 1 {
			return nil, fosite.ErrInvalidRequest
		}
	}
	if form.Get("resource") != h.store.resource {
		return nil, errInvalidTarget
	}
	if form.Get("response_type") != "code" || (form.Get("response_mode") != "" && form.Get("response_mode") != "query") {
		return nil, fosite.ErrUnsupportedResponseType
	}
	if form.Get("code_challenge_method") != "S256" {
		return nil, fosite.ErrInvalidRequest
	}
	challenge, err := base64.RawURLEncoding.DecodeString(form.Get("code_challenge"))
	if err != nil || len(challenge) != 32 {
		return nil, fosite.ErrInvalidRequest
	}
	scopes := strings.Fields(form.Get("scope"))
	if len(scopes) == 0 {
		form.Set("scope", identity.ScopeMCP)
		scopes = []string{identity.ScopeMCP}
	}
	if !slices.Contains(scopes, identity.ScopeMCP) {
		return nil, fosite.ErrInvalidScope
	}
	for _, scope := range scopes {
		if scope != identity.ScopeMCP && scope != scopeOfflineAccess {
			return nil, fosite.ErrInvalidScope
		}
	}
	c, err := h.ids.OAuthClient(ctx, form.Get("client_id"))
	if err != nil {
		return nil, storageError(err)
	}
	matched := false
	for _, registered := range c.RedirectURIs {
		if OAuthRedirectURI(registered, form.Get("redirect_uri")) {
			matched = true
			break
		}
	}
	if !matched {
		return nil, fosite.ErrInvalidRequest
	}
	ctx = context.WithValue(ctx, validatedRedirectKey{}, validatedRedirect{clientID: c.ID, uri: form.Get("redirect_uri")})
	// An explicit query response mode is the default. Normalize it before
	// Fosite, whose DefaultClient has no optional ResponseModeClient methods.
	r := &http.Request{Method: http.MethodGet, URL: &url.URL{Path: "/oauth/authorize", RawQuery: safeForm(form).Encode()}, Header: make(http.Header)}
	ar, err := h.provider.NewAuthorizeRequest(ctx, r)
	if err != nil {
		return nil, err
	}
	ar.SetRequestedAudience(fosite.Arguments{h.store.resource})
	return ar, nil
}

func (h *Handler) authorize(w http.ResponseWriter, r *http.Request) {
	consentHeaders(w)
	var pending identity.OAuthPending
	var data pendingRequest
	var binding []byte
	user, signedIn := authn.User(r.Context())
	if id := r.URL.Query().Get("request"); id != "" {
		binding = h.browser(w, r, false)
		if len(r.URL.Query()) != 1 || len(binding) == 0 {
			protocolError(w, fosite.ErrInvalidRequest)
			return
		}
		var err error
		pending, err = h.ids.OAuthPending(r.Context(), id, binding)
		if err != nil {
			protocolError(w, fosite.ErrInvalidRequest)
			return
		}
		if err = json.Unmarshal(pending.Data, &data); err != nil {
			h.fail(w, r, err)
			return
		}
	} else {
		form := r.URL.Query()
		if len(r.URL.RawQuery) > 16384 {
			protocolError(w, fosite.ErrInvalidRequest)
			return
		}
		if !signedIn && !h.allowClient(w, r) {
			return
		}
		if _, err := h.resolveClient(r.Context(), form.Get("client_id")); err != nil {
			protocolError(w, fosite.ErrInvalidClient)
			return
		}
		if _, err := h.authorizationRequest(r.Context(), form); err != nil {
			protocolError(w, err)
			return
		}
		if !signedIn {
			// Nothing is stored for a visitor who may never sign in: the
			// request itself comes back through the login page.
			http.Redirect(w, r, "/login?next="+url.QueryEscape("/oauth/authorize?"+safeForm(form).Encode()), http.StatusSeeOther)
			return
		}
		binding = h.browser(w, r, true)
		data = pendingRequest{Form: safeForm(form), Nonce: randomValue()}
		encoded, err := json.Marshal(data)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		pending, err = h.ids.CreateOAuthPending(r.Context(), identity.OAuthPending{ClientID: form.Get("client_id"), BrowserHash: binding, Data: encoded})
		if err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if !signedIn {
		http.Redirect(w, r, "/login?next="+url.QueryEscape("/oauth/authorize?request="+url.QueryEscape(pending.ID)), http.StatusSeeOther)
		return
	}
	ar, err := h.authorizationRequest(r.Context(), data.Form)
	if err != nil {
		protocolError(w, err)
		return
	}
	consentRedirect(w, ar.GetRedirectURI())
	// A grant acts in one team. Remembered consent skips the page only for
	// a user with exactly one active team; with several, the user picks
	// each time (reconnecting is how an agent switches team). It never skips
	// the page for a loopback callback: any program on the computer can
	// listen there and claim to be the app.
	ms, err := h.ids.Memberships(r.Context(), user.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if len(ms) == 1 && !loopbackCallback(ar.GetRedirectURI()) {
		remembered, err := h.ids.HasOAuthConsent(r.Context(), user.ID, ms[0].Team.ID, pending.ClientID, []string{identity.ScopeMCP})
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if remembered {
			h.complete(w, r, pending.ID, binding, user.ID, ms[0].Team.ID, true)
			return
		}
	}
	client, err := h.ids.OAuthClient(r.Context(), pending.ClientID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	view := consentView{Site: h.site, Title: "Connect app", ClientName: client.Name, ClientID: client.ID, Email: user.Email,
		Callback: ar.GetRedirectURI().Host, Loopback: loopbackCallback(ar.GetRedirectURI()), SelfRegistered: client.MetadataURL == "",
		RequestID: pending.ID, Nonce: approvalNonce(data.Nonce, user.ID), ShowTeam: h.teams}
	switch len(ms) {
	case 0:
		view.NoTeam = true
	case 1:
		view.Team = ms[0].Team
	default:
		view.Teams = append(view.Teams, ui.Option{Value: "", Label: "Choose a team"})
		for _, m := range ms {
			view.Teams = append(view.Teams, ui.Option{Value: m.Team.ID, Label: m.Team.Name})
		}
	}
	if err := h.pages.Render(w, r, http.StatusOK, "consent", view); err != nil {
		h.fail(w, r, err)
	}
}

func loopbackCallback(u *url.URL) bool { return u.Scheme == "http" && nativeLoopbackHost(u.Hostname()) }

// consentView is the consent page. Exactly one of NoTeam (the user has no
// active team: only Deny), Team (one team, sent as a hidden field) or Teams
// (a select of two or more, first a placeholder) is set. ShowTeam names
// the team while teams are on. Callback is the host that receives access;
// Loopback means it is this computer. SelfRegistered apps chose their own
// name, with no web address behind it.
type consentView struct {
	Callback                                             string
	Loopback, SelfRegistered                             bool
	Site                                                 ui.Site
	Title, ClientName, ClientID, Email, RequestID, Nonce string
	Team                                                 identity.Team
	Teams                                                []ui.Option
	ShowTeam, NoTeam                                     bool
}

func (h *Handler) consent(w http.ResponseWriter, r *http.Request) {
	consentHeaders(w)
	if !authn.SameOrigin(r) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	user, ok := authn.User(r.Context())
	if !ok {
		http.Error(w, "Sign in required", http.StatusUnauthorized)
		return
	}
	if err := parseProtocolForm(w, r); err != nil {
		protocolError(w, err)
		return
	}
	decision := r.PostForm.Get("decision")
	if decision != "allow" && decision != "deny" {
		protocolError(w, fosite.ErrInvalidRequest)
		return
	}
	binding := h.browser(w, r, false)
	if len(binding) == 0 {
		protocolError(w, fosite.ErrInvalidRequest)
		return
	}
	p, err := h.ids.OAuthPending(r.Context(), r.PostForm.Get("request"), binding)
	if err != nil {
		protocolError(w, fosite.ErrInvalidRequest)
		return
	}
	var data pendingRequest
	if err := json.Unmarshal(p.Data, &data); err != nil {
		h.fail(w, r, err)
		return
	}
	if subtle.ConstantTimeCompare([]byte(approvalNonce(data.Nonce, user.ID)), []byte(r.PostForm.Get("nonce"))) != 1 {
		protocolError(w, fosite.ErrInvalidRequest)
		return
	}
	// Allow needs a team; identity rejects one the user is not in.
	team := r.PostForm.Get("team")
	if decision == "allow" && team == "" {
		protocolError(w, fosite.ErrInvalidRequest)
		return
	}
	h.complete(w, r, p.ID, binding, user.ID, team, decision == "allow")
}

func (h *Handler) complete(w http.ResponseWriter, r *http.Request, id string, binding []byte, userID, teamID string, allow bool) {
	var ar fosite.AuthorizeRequester
	var response fosite.AuthorizeResponder
	err := h.ids.OAuthTransaction(r.Context(), func(ctx context.Context) error {
		p, err := h.ids.ConsumeOAuthPending(ctx, id, binding)
		if err != nil {
			return fosite.ErrInvalidRequest
		}
		var data pendingRequest
		if err := json.Unmarshal(p.Data, &data); err != nil {
			return err
		}
		ar, err = h.authorizationRequest(ctx, data.Form)
		if err != nil {
			return err
		}
		if !allow {
			return nil
		}
		// Identity checks the client and renews its retention with the grant.
		conn, err := h.ids.CreateOAuthConnection(ctx, userID, teamID, p.ClientID, h.store.resource, []string{identity.ScopeMCP})
		if err != nil {
			return err
		}
		if err := h.ids.RememberOAuthConsent(ctx, userID, teamID, p.ClientID, []string{identity.ScopeMCP}); err != nil {
			return err
		}
		for _, scope := range ar.GetRequestedScopes() {
			ar.GrantScope(scope)
		}
		ar.GrantAudience(h.store.resource)
		response, err = h.provider.NewAuthorizeResponse(ctx, ar, &session{Subject: userID, TeamID: teamID, ConnectionID: conn.ID, Resource: h.store.resource})
		return err
	})
	if err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			err = fosite.ErrInvalidRequest
		}
		protocolError(w, err)
		return
	}
	if !allow {
		consentRedirect(w, ar.GetRedirectURI())
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.provider.WriteAuthorizeError(r.Context(), w, ar, fosite.ErrAccessDenied)
		return
	}
	consentRedirect(w, ar.GetRedirectURI())
	w.Header().Set("Referrer-Policy", "no-referrer")
	h.provider.WriteAuthorizeResponse(r.Context(), w, ar, response)
}
