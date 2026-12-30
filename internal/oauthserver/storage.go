package oauthserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/ory/fosite"
)

// session contains only adapter state. No bearer credential enters a snapshot.
// TeamID is the connection's team; get overwrites it from the connection.
type session struct {
	Subject, TeamID, ConnectionID, Resource string
	Expires                                 map[fosite.TokenType]time.Time
}

func (s *session) SetExpiresAt(k fosite.TokenType, t time.Time) {
	if s.Expires == nil {
		s.Expires = make(map[fosite.TokenType]time.Time)
	}
	s.Expires[k] = t
}
func (s *session) GetExpiresAt(k fosite.TokenType) time.Time { return s.Expires[k] }
func (s *session) GetUsername() string                       { return "" }
func (s *session) GetSubject() string                        { return s.Subject }
func (s *session) Clone() fosite.Session {
	c := *s
	c.Expires = make(map[fosite.TokenType]time.Time, len(s.Expires))
	for k, v := range s.Expires {
		c.Expires[k] = v
	}
	return &c
}

type snapshot struct {
	ID, ClientID                                                     string
	RequestedAt                                                      time.Time
	RequestedScope, GrantedScope, RequestedAudience, GrantedAudience []string
	Form                                                             url.Values
	Session                                                          session
}

func safeForm(v url.Values) url.Values {
	out := url.Values{}
	for _, k := range []string{"redirect_uri", "resource", "code_challenge", "code_challenge_method", "response_type", "scope", "client_id", "state"} {
		if values, ok := v[k]; ok {
			out[k] = append([]string(nil), values...)
		}
	}
	return out
}

// bridge deliberately does not implement fosite/storage.Transactional. The HTTP
// adapter owns the complete identity transaction, including validation reads.
type bridge struct {
	ids      *identity.Service
	resource string
	now      func() time.Time
}

type validatedRedirectKey struct{}
type validatedRedirect struct{ clientID, uri string }

func (b *bridge) GetClient(ctx context.Context, id string) (fosite.Client, error) {
	c, err := b.ids.OAuthClient(ctx, id)
	if err != nil {
		return nil, storageError(err)
	}
	redirects := append([]string(nil), c.RedirectURIs...)
	// Fosite supports varying literal-loopback ports but not localhost ports.
	// The metadata helper has already matched this exact requested redirect.
	if allowed, ok := ctx.Value(validatedRedirectKey{}).(validatedRedirect); ok && allowed.clientID == id {
		redirects = append(redirects, allowed.uri)
	}
	return &fosite.DefaultClient{ID: c.ID, RedirectURIs: redirects, GrantTypes: c.GrantTypes,
		ResponseTypes: []string{"code"}, Scopes: []string{identity.ScopeMCP, scopeOfflineAccess}, Audience: []string{b.resource}, Public: true}, nil
}
func (*bridge) ClientAssertionJWTValid(context.Context, string) error { return fosite.ErrInvalidClient }
func (*bridge) SetClientAssertionJWT(context.Context, string, time.Time) error {
	return fosite.ErrInvalidClient
}

func storageError(err error) error {
	if errors.Is(err, identity.ErrNotFound) {
		return fosite.ErrNotFound
	}
	return err
}

func (b *bridge) create(ctx context.Context, kind identity.OAuthSessionKind, sig string, r fosite.Requester) error {
	s, ok := r.GetSession().(*session)
	if !ok {
		return errors.New("oauthserver: invalid session type")
	}
	conn, err := b.ids.CheckOAuthConnection(ctx, s.ConnectionID)
	if err != nil {
		return storageError(err)
	}
	if s.Subject != conn.UserID || r.GetClient().GetID() != conn.ClientID || s.Resource != conn.Resource || s.TeamID != conn.TeamID {
		return fosite.ErrNotFound
	}
	typeKey := fosite.AuthorizeCode
	if kind == identity.OAuthAccess {
		typeKey = fosite.AccessToken
	}
	if kind == identity.OAuthRefresh {
		typeKey = fosite.RefreshToken
	}
	lifespan := identity.OAuthCodeTTL
	if kind == identity.OAuthAccess {
		lifespan = identity.OAuthAccessTTL
	}
	if kind == identity.OAuthRefresh {
		lifespan = identity.OAuthRefreshIdle
	}
	// Identity and this adapter share one clock. Fosite also writes expiry
	// using time.Now; stamp the authoritative persisted deadline here so
	// injected clocks and connection caps govern every credential equally.
	exp := b.now().Add(lifespan)
	if exp.After(conn.ExpiresAt) {
		exp = conn.ExpiresAt
	}
	s.SetExpiresAt(typeKey, exp)
	data, err := json.Marshal(snapshot{ID: r.GetID(), ClientID: r.GetClient().GetID(), RequestedAt: r.GetRequestedAt(),
		RequestedScope: r.GetRequestedScopes(), GrantedScope: r.GetGrantedScopes(), RequestedAudience: r.GetRequestedAudience(),
		GrantedAudience: r.GetGrantedAudience(), Form: safeForm(r.GetRequestForm()), Session: *s})
	if err != nil {
		return err
	}
	return b.ids.CreateOAuthSession(ctx, identity.OAuthSession{Kind: kind, Signature: sig, RequestID: r.GetID(),
		ConnectionID: s.ConnectionID, UserID: s.Subject, ClientID: r.GetClient().GetID(), TeamID: s.TeamID, Data: data,
		ExpiresAt: exp, RetainUntil: conn.AbsoluteExpiresAt})
}

func (b *bridge) get(ctx context.Context, kind identity.OAuthSessionKind, sig string, target fosite.Session) (fosite.Requester, error) {
	record, err := b.ids.OAuthSession(ctx, kind, sig)
	used := errors.Is(err, identity.ErrOAuthUsed)
	if err != nil && !used {
		return nil, storageError(err)
	}
	var snap snapshot
	if err := json.Unmarshal(record.Data, &snap); err != nil {
		return nil, err
	}
	client, err := b.GetClient(ctx, snap.ClientID)
	if err != nil {
		return nil, err
	}
	// The connection's team is authoritative over the snapshot's.
	snap.Session.TeamID = record.TeamID
	if out, ok := target.(*session); ok {
		*out = snap.Session
	} else {
		target = &snap.Session
	}
	r := &fosite.Request{ID: snap.ID, RequestedAt: snap.RequestedAt, Client: client, RequestedScope: snap.RequestedScope,
		GrantedScope: snap.GrantedScope, RequestedAudience: snap.RequestedAudience, GrantedAudience: snap.GrantedAudience,
		Form: snap.Form, Session: target}
	if used {
		if kind == identity.OAuthCode {
			return r, fosite.ErrInvalidatedAuthorizeCode
		}
		return r, fosite.ErrInactiveToken
	}
	return r, nil
}

func (b *bridge) CreateAuthorizeCodeSession(c context.Context, s string, r fosite.Requester) error {
	return b.create(c, identity.OAuthCode, s, r)
}
func (b *bridge) GetAuthorizeCodeSession(c context.Context, s string, r fosite.Session) (fosite.Requester, error) {
	return b.get(c, identity.OAuthCode, s, r)
}
func (b *bridge) InvalidateAuthorizeCodeSession(c context.Context, s string) error {
	return storageError(b.ids.ConsumeOAuthSession(c, identity.OAuthCode, s))
}
func (b *bridge) CreateAccessTokenSession(c context.Context, s string, r fosite.Requester) error {
	return b.create(c, identity.OAuthAccess, s, r)
}
func (b *bridge) GetAccessTokenSession(c context.Context, s string, r fosite.Session) (fosite.Requester, error) {
	return b.get(c, identity.OAuthAccess, s, r)
}
func (b *bridge) DeleteAccessTokenSession(c context.Context, s string) error {
	return storageError(b.ids.DeleteOAuthSession(c, identity.OAuthAccess, s))
}
func (b *bridge) CreateRefreshTokenSession(c context.Context, s, _ string, r fosite.Requester) error {
	return b.create(c, identity.OAuthRefresh, s, r)
}
func (b *bridge) GetRefreshTokenSession(c context.Context, s string, r fosite.Session) (fosite.Requester, error) {
	return b.get(c, identity.OAuthRefresh, s, r)
}
func (b *bridge) DeleteRefreshTokenSession(c context.Context, s string) error {
	err := b.ids.DeleteOAuthSession(c, identity.OAuthRefresh, s)
	// Fosite's replay handler deletes an already consumed token. Identity has
	// already recorded family revocation; deletion is idempotent for Fosite.
	if errors.Is(err, identity.ErrOAuthUsed) {
		return nil
	}
	return storageError(err)
}
func (b *bridge) RotateRefreshToken(c context.Context, _ string, s string) error {
	r, err := b.ids.OAuthSession(c, identity.OAuthRefresh, s)
	if err != nil {
		return storageError(err)
	}
	if err := b.ids.ConsumeOAuthSession(c, identity.OAuthRefresh, s); err != nil {
		return storageError(err)
	}
	_, err = b.ids.RefreshOAuthConnection(c, r.ConnectionID)
	return storageError(err)
}
func (b *bridge) RevokeRefreshToken(c context.Context, id string) error {
	return storageError(b.ids.DeleteOAuthRequestSessions(c, identity.OAuthRefresh, id))
}
func (b *bridge) RevokeAccessToken(c context.Context, id string) error {
	return storageError(b.ids.DeleteOAuthRequestSessions(c, identity.OAuthAccess, id))
}
func (b *bridge) CreatePKCERequestSession(c context.Context, s string, r fosite.Requester) error {
	return b.create(c, identity.OAuthPKCE, s, r)
}
func (b *bridge) GetPKCERequestSession(c context.Context, s string, r fosite.Session) (fosite.Requester, error) {
	return b.get(c, identity.OAuthPKCE, s, r)
}
func (b *bridge) DeletePKCERequestSession(c context.Context, s string) error {
	return storageError(b.ids.DeleteOAuthSession(c, identity.OAuthPKCE, s))
}
