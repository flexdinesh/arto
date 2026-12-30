// Package oauthserver adapts Fosite to identity's transport-free OAuth storage.
package oauthserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/ory/fosite"
	"github.com/ory/fosite/compose"
	"github.com/ory/fosite/handler/oauth2"
)

type Options struct {
	CookieNamespace string
	Identity        *identity.Service
	// Auth names the client address for [rate_limit]. Required.
	Auth   *authn.Authn
	Site   ui.Site
	Logger *slog.Logger
	Now    func() time.Time
	// Teams is [teams] enabled: the consent page and token response name
	// the connection's team.
	Teams bool
}

// scopeOfflineAccess is the protocol scope a client requests for refresh
// tokens; the only grantable permission is identity.ScopeMCP.
const scopeOfflineAccess = "offline_access"

var (
	errInvalidTarget         = &fosite.RFC6749Error{ErrorField: "invalid_target", CodeField: http.StatusBadRequest}
	errInvalidClientMetadata = &fosite.RFC6749Error{ErrorField: "invalid_client_metadata", CodeField: http.StatusBadRequest}
)

type Handler struct {
	cookieNamespace string
	ids             *identity.Service
	auth            *authn.Authn
	site            ui.Site
	logger          *slog.Logger
	now             func() time.Time
	store           *bridge
	provider        fosite.OAuth2Provider
	strategy        *oauth2.HMACSHAStrategy
	pages           *ui.Pages
	teams           bool
}

func New(ctx context.Context, o Options) (*Handler, error) {
	u, err := url.Parse(o.Site.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))) {
		return nil, errors.New("oauthserver: issuer must be an HTTPS origin (HTTP loopback allowed for development)")
	}
	if o.Identity == nil || o.Auth == nil {
		return nil, errors.New("oauthserver: identity and auth required")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	key, err := o.Identity.OAuthHMACKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("oauthserver: signing key: %w", err)
	}
	now := func() time.Time { return o.Now().UTC().Truncate(time.Millisecond) }
	h := &Handler{ids: o.Identity, auth: o.Auth, site: o.Site.WithDefaults(), logger: o.Logger, now: now, pages: consentPages(), cookieNamespace: o.CookieNamespace, teams: o.Teams}
	h.store = &bridge{ids: o.Identity, resource: o.Site.BaseURL + "/mcp", now: now}
	config := &fosite.Config{GlobalSecret: key, AccessTokenLifespan: identity.OAuthAccessTTL, AuthorizeCodeLifespan: identity.OAuthCodeTTL,
		RefreshTokenLifespan: identity.OAuthRefreshIdle, RefreshTokenScopes: []string{}, EnforcePKCE: true,
		RedirectSecureChecker: func(_ context.Context, u *url.URL) bool { return OAuthRedirectURI(u.String(), u.String()) }}
	h.strategy = compose.NewOAuth2HMACStrategy(config)
	h.provider = compose.Compose(config, h.store, h.strategy, compose.OAuth2AuthorizeExplicitFactory,
		compose.OAuth2RefreshTokenGrantFactory, compose.OAuth2PKCEFactory)
	return h, nil
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("/.well-known/oauth-authorization-server", h.authorizationMetadata)
	mux.HandleFunc("/.well-known/oauth-protected-resource", h.resourceMetadata)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", h.resourceMetadata)
	mux.HandleFunc("POST /oauth/register", h.registerClient)
	mux.HandleFunc("GET /oauth/authorize", h.authorize)
	mux.HandleFunc("POST /oauth/authorize", h.consent)
	mux.HandleFunc("POST /oauth/token", h.token)
	mux.HandleFunc("POST /oauth/revoke", h.revoke)
}

func (h *Handler) ResourceMetadataURL() string {
	return h.site.BaseURL + "/.well-known/oauth-protected-resource/mcp"
}

func randomValue() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Authentication precedes replay lookup. Expiry is checked on persisted state
// afterward, so expired consumed credentials still trigger replay revocation.
func credentialProbe() *fosite.Request {
	exp := time.Now().UTC().Add(time.Minute)
	return &fosite.Request{Session: &session{Expires: map[fosite.TokenType]time.Time{
		fosite.AuthorizeCode: exp, fosite.AccessToken: exp, fosite.RefreshToken: exp,
	}}}
}

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func protocolError(w http.ResponseWriter, err error) {
	if errors.Is(err, identity.ErrOAuthBusy) {
		// A concurrent exchange won; nothing was stored, so a retry is safe.
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "temporarily_unavailable"})
		return
	}
	e := fosite.ErrorToRFC6749Error(err)
	writeJSON(w, e.CodeField, map[string]string{"error": e.ErrorField})
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if ui.ClientGone(r, err) {
		return
	}
	h.logger.ErrorContext(r.Context(), "OAuth request failed", "err", err)
	protocolError(w, fosite.ErrServerError)
}

func parseProtocolForm(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		return fosite.ErrInvalidRequest
	}
	if err := r.ParseForm(); err != nil {
		return fosite.ErrInvalidRequest
	}
	if len(r.URL.Query()) > 0 {
		return fosite.ErrInvalidRequest
	}
	for _, values := range r.PostForm {
		if len(values) != 1 {
			return fosite.ErrInvalidRequest
		}
	}
	return nil
}

func (h *Handler) token(w http.ResponseWriter, r *http.Request) {
	if err := parseProtocolForm(w, r); err != nil {
		protocolError(w, err)
		return
	}
	// Only the advertised public-client authentication method is supported.
	if r.Header.Get("Authorization") != "" || r.PostForm.Has("client_secret") || r.PostForm.Has("client_assertion") || r.PostForm.Has("client_assertion_type") {
		protocolError(w, fosite.ErrInvalidClient)
		return
	}
	grant := r.PostForm.Get("grant_type")
	if grant != "authorization_code" && grant != "refresh_token" {
		protocolError(w, fosite.ErrUnsupportedGrantType)
		return
	}
	resource := r.PostForm.Get("resource")
	if resource != h.store.resource && !(grant == "refresh_token" && resource == "") {
		protocolError(w, errInvalidTarget)
		return
	}
	var request fosite.AccessRequester
	var response fosite.AccessResponder
	err := h.ids.OAuthTransaction(r.Context(), func(ctx context.Context) error {
		var err error
		// Authenticate the complete credential before a signature lookup can
		// detect replay and revoke its connection.
		probe := credentialProbe()
		if grant == "authorization_code" {
			err = h.strategy.ValidateAuthorizeCode(ctx, probe, r.PostForm.Get("code"))
		} else {
			err = h.strategy.ValidateRefreshToken(ctx, probe, r.PostForm.Get("refresh_token"))
		}
		if err != nil {
			return fosite.ErrInvalidGrant
		}
		// Bind the credential before Fosite's storage reads can record replay.
		kind := identity.OAuthCode
		credential := r.PostForm.Get("code")
		if grant == "refresh_token" {
			kind = identity.OAuthRefresh
			credential = r.PostForm.Get("refresh_token")
		}
		sig := h.strategy.AccessTokenSignature(ctx, credential)
		if _, err := h.ids.OAuthClientSession(ctx, r.PostForm.Get("client_id"), kind, sig); err != nil {
			if errors.Is(err, identity.ErrNotFound) || errors.Is(err, identity.ErrOAuthUsed) {
				return fosite.ErrInvalidGrant
			}
			return err
		}
		request, err = h.provider.NewAccessRequest(ctx, r, &session{})
		if err != nil {
			return err
		}
		s, ok := request.GetSession().(*session)
		if !ok || s.Resource != h.store.resource {
			return fosite.ErrInvalidGrant
		}
		response, err = h.provider.NewAccessResponse(ctx, request)
		return err
	})
	if err != nil {
		protocolError(w, err)
		return
	}
	// Fosite computes this with its wall clock. The persisted deadline uses
	// our configured clock and may be capped by connection absolute expiry.
	response.SetExpiresIn(request.GetSession().GetExpiresAt(fosite.AccessToken).Sub(h.now()))
	// With teams on, name the connection's team for the client (RFC 6749
	// section 5.1 allows extra parameters), read after the transaction.
	if s, ok := request.GetSession().(*session); ok && h.teams {
		if m, err := h.ids.MembershipByTeam(r.Context(), s.Subject, s.TeamID); err == nil {
			response.SetExtra("arto_team_slug", m.Team.Slug)
			response.SetExtra("arto_team_name", m.Team.Name)
		} else if !errors.Is(err, identity.ErrNotFound) {
			h.logger.ErrorContext(r.Context(), "OAuth team lookup failed", "err", err)
		}
	}
	h.provider.WriteAccessResponse(r.Context(), w, request, response)
}

func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) {
	if err := parseProtocolForm(w, r); err != nil {
		protocolError(w, err)
		return
	}
	// Public clients identify themselves. Unknown tokens are deliberately success.
	if r.PostForm.Get("client_id") == "" || r.Header.Get("Authorization") != "" || r.PostForm.Get("client_secret") != "" {
		protocolError(w, fosite.ErrInvalidClient)
		return
	}
	err := h.ids.OAuthTransaction(r.Context(), func(ctx context.Context) error {
		client, err := h.store.GetClient(ctx, r.PostForm.Get("client_id"))
		if err != nil {
			return fosite.ErrInvalidClient
		}
		for _, kind := range []identity.OAuthSessionKind{identity.OAuthAccess, identity.OAuthRefresh} {
			probe := credentialProbe()
			if kind == identity.OAuthAccess {
				err = h.strategy.ValidateAccessToken(ctx, probe, r.PostForm.Get("token"))
			} else {
				err = h.strategy.ValidateRefreshToken(ctx, probe, r.PostForm.Get("token"))
			}
			if err != nil {
				continue
			}
			sig := h.strategy.AccessTokenSignature(ctx, r.PostForm.Get("token"))
			record, err := h.ids.OAuthClientSession(ctx, client.GetID(), kind, sig)
			if errors.Is(err, identity.ErrNotFound) || errors.Is(err, identity.ErrOAuthUsed) {
				continue
			}
			if err != nil {
				return err
			}
			if kind == identity.OAuthAccess {
				err = h.strategy.ValidateAccessToken(ctx, &fosite.Request{Session: &session{Expires: map[fosite.TokenType]time.Time{fosite.AccessToken: record.ExpiresAt}}}, r.PostForm.Get("token"))
			} else {
				err = h.strategy.ValidateRefreshToken(ctx, &fosite.Request{Session: &session{Expires: map[fosite.TokenType]time.Time{fosite.RefreshToken: record.ExpiresAt}}}, r.PostForm.Get("token"))
			}
			if err != nil {
				continue
			}
			return h.ids.RevokeOAuthConnection(ctx, record.UserID, record.ConnectionID)
		}
		return nil
	})
	if errors.Is(err, identity.ErrOAuthUsed) {
		err = nil
	}
	if err != nil {
		protocolError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// TokenVerifier checks an access token on the read pool (no transaction): it
// records no replay, and the connection touch writes at most once a minute.
// It returns the token's user, its connection's team (Extra["team"]) and
// source (Extra["via"]).
func (h *Handler) TokenVerifier() auth.TokenVerifier {
	return func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		info, err := h.verifyAccess(ctx, token)
		if errors.Is(err, fosite.ErrNotFound) || errors.Is(err, identity.ErrNotFound) {
			return nil, auth.ErrInvalidToken
		}
		if err != nil {
			h.logger.ErrorContext(ctx, "OAuth token verification failed", "err", err)
			return nil, errors.New("internal error verifying token")
		}
		return info, nil
	}
}

func (h *Handler) verifyAccess(ctx context.Context, token string) (*auth.TokenInfo, error) {
	if err := h.strategy.ValidateAccessToken(ctx, credentialProbe(), token); err != nil {
		return nil, fosite.ErrNotFound
	}
	r, err := h.store.GetAccessTokenSession(ctx, h.strategy.AccessTokenSignature(ctx, token), &session{})
	if err != nil {
		return nil, err
	}
	if err := h.strategy.ValidateAccessToken(ctx, r, token); err != nil {
		return nil, fosite.ErrNotFound
	}
	s, ok := r.GetSession().(*session)
	if !ok || s.Resource != h.store.resource || s.TeamID == "" {
		return nil, fosite.ErrNotFound
	}
	if err := h.ids.TouchOAuthConnection(ctx, s.ConnectionID); err != nil {
		return nil, err
	}
	return &auth.TokenInfo{UserID: s.Subject, Scopes: []string{identity.ScopeMCP}, Expiration: s.GetExpiresAt(fosite.AccessToken), Extra: map[string]interface{}{"via": "oauth:" + s.ConnectionID, "team": s.TeamID}}, nil
}

func metadataJSON(w http.ResponseWriter, r *http.Request, data interface{}) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, data)
}
func (h *Handler) authorizationMetadata(w http.ResponseWriter, r *http.Request) {
	metadataJSON(w, r, map[string]interface{}{
		"issuer": h.site.BaseURL, "authorization_endpoint": h.site.BaseURL + "/oauth/authorize", "token_endpoint": h.site.BaseURL + "/oauth/token",
		"registration_endpoint": h.site.BaseURL + "/oauth/register", "revocation_endpoint": h.site.BaseURL + "/oauth/revoke",
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
		"scopes_supported": []string{identity.ScopeMCP, scopeOfflineAccess}, "code_challenge_methods_supported": []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"}, "client_id_metadata_document_supported": true,
	})
}
func (h *Handler) resourceMetadata(w http.ResponseWriter, r *http.Request) {
	metadataJSON(w, r, map[string]interface{}{
		"resource": h.store.resource, "authorization_servers": []string{h.site.BaseURL}, "scopes_supported": []string{identity.ScopeMCP}, "bearer_methods_supported": []string{"header"},
	})
}

// allowClient counts an anonymous request that stores an app's registration
// or fetches its metadata, and answers 429 past the client's rate limit.
func (h *Handler) allowClient(w http.ResponseWriter, r *http.Request) bool {
	err := h.ids.AllowClient(r.Context(), identity.ClientRegister, h.auth.ClientAddr(r))
	if te, ok := errors.AsType[*identity.ThrottleError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(int(te.RetryAfter/time.Second), 1)))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "temporarily_unavailable"})
		return false
	}
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	return true
}

func (h *Handler) registerClient(w http.ResponseWriter, r *http.Request) {
	if !h.allowClient(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	var meta ClientMetadata
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&meta); err != nil {
		protocolError(w, fosite.ErrInvalidRequest)
		return
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		protocolError(w, fosite.ErrInvalidRequest)
		return
	}
	if meta.ClientID != "" || (meta.TokenEndpointAuthMethod != "" && meta.TokenEndpointAuthMethod != "none") {
		protocolError(w, errInvalidClientMetadata)
		return
	}
	if err := ValidateClientMetadata(meta, ""); err != nil {
		protocolError(w, errInvalidClientMetadata)
		return
	}
	meta.ClientID = "arto_client_" + randomValue()
	meta.TokenEndpointAuthMethod = "none"
	if len(meta.GrantTypes) == 0 {
		meta.GrantTypes = []string{"authorization_code"}
	}
	if len(meta.ResponseTypes) == 0 {
		meta.ResponseTypes = []string{"code"}
	}
	err := h.ids.SaveOAuthClient(r.Context(), identity.OAuthClient{ID: meta.ClientID, Name: meta.ClientName, RedirectURIs: meta.RedirectURIs,
		GrantTypes: meta.GrantTypes})
	if errors.Is(err, identity.ErrOAuthLimit) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "temporarily_unavailable"})
		return
	}
	var invalid *identity.ValidationError
	if errors.As(err, &invalid) {
		protocolError(w, errInvalidClientMetadata)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, meta)
}

// resolveClient performs CIMD network work before any exchange transaction.
func (h *Handler) resolveClient(ctx context.Context, id string) (identity.OAuthClient, error) {
	if !strings.HasPrefix(id, "https://") {
		c, err := h.ids.OAuthClient(ctx, id)
		if err == nil {
			return c, nil
		}
		if !errors.Is(err, identity.ErrNotFound) {
			return c, err
		}
		return c, fosite.ErrInvalidClient
	}
	meta, _, err := FetchClientMetadata(ctx, id)
	if err != nil {
		return identity.OAuthClient{}, fosite.ErrInvalidClient
	}
	if len(meta.GrantTypes) == 0 {
		meta.GrantTypes = []string{"authorization_code"}
	}
	// Always fetch on new browser authorizations, including no-store metadata.
	// Retain the validated registration for existing token exchanges; this is
	// credential state rather than a cache used for new authorizations.
	c := identity.OAuthClient{ID: id, Name: meta.ClientName, MetadataURL: id, RedirectURIs: meta.RedirectURIs, GrantTypes: meta.GrantTypes}
	if err := h.ids.SaveOAuthClient(ctx, c); err != nil {
		return c, err
	}
	return c, nil
}
