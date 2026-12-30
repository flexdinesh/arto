package identity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/flexdinesh/arto/internal/store"
)

// SaveOAuthClient stores public-client metadata. Fetch policy and redirect
// matching belong to the adapter; basic metadata validity is enforced here too.
// A client without a connection expires after OAuthUnusedClientTTL, and the
// oldest of those make room when the table is full.
func (s *Service) SaveOAuthClient(ctx context.Context, client OAuthClient) error {
	if err := validOAuthString("client_id", client.ID, 2048); err != nil {
		return err
	}
	client.Name = strings.TrimSpace(client.Name)
	if err := validOAuthString("client_name", client.Name, 256); err != nil {
		return err
	}
	if len(client.RedirectURIs) < 1 || len(client.RedirectURIs) > 16 {
		return invalid("redirect_uris", "must contain 1 to 16 redirect URIs")
	}
	for _, raw := range client.RedirectURIs {
		if err := validateOAuthRedirect(raw); err != nil {
			return err
		}
	}
	if client.MetadataURL != "" {
		u, err := url.Parse(client.MetadataURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || client.ID != client.MetadataURL {
			return invalid("metadata_url", "must be an HTTPS URL equal to client_id, without credentials or fragment")
		}
	}
	if len(client.GrantTypes) == 0 {
		client.GrantTypes = []string{"authorization_code"}
	}
	if len(client.GrantTypes) > 2 || !slices.Contains(client.GrantTypes, "authorization_code") {
		return invalid("grant_types", "must include authorization_code and may include refresh_token")
	}
	for i, grant := range client.GrantTypes {
		if grant != "authorization_code" && grant != "refresh_token" || slices.Contains(client.GrantTypes[:i], grant) {
			return invalid("grant_types", "must contain unique authorization_code and optional refresh_token grants")
		}
	}
	now := s.clock()
	if client.ExpiresAt.IsZero() {
		client.ExpiresAt = now.Add(OAuthUnusedClientTTL)
	}
	if !now.Before(client.ExpiresAt) || client.ExpiresAt.After(now.Add(OAuthAbsolute)) {
		return invalid("expires_at", "must be in the future and at most 90 days away")
	}
	redirects, err := json.Marshal(client.RedirectURIs)
	if err != nil {
		return fmt.Errorf("identity: encode OAuth redirects: %w", err)
	}
	grants, err := json.Marshal(client.GrantTypes)
	if err != nil {
		return fmt.Errorf("identity: encode OAuth grants: %w", err)
	}
	return s.oauthOp(ctx, func(ctx context.Context) error {
		q := s.oauthQuery(ctx)
		if err := s.cleanupOAuth(ctx, q, now); err != nil {
			return err
		}
		var exists int
		if err := q.QueryRowContext(ctx, `SELECT count(*) FROM oauth_clients WHERE id = $1`, client.ID).Scan(&exists); err != nil {
			return fmt.Errorf("identity: find OAuth client: %w", err)
		}
		if exists == 0 {
			if err := makeOAuthRoom(ctx, q, "oauth_clients", `NOT EXISTS (SELECT 1 FROM oauth_connections c WHERE c.client_id = t.id)
				AND NOT EXISTS (SELECT 1 FROM oauth_pending p WHERE p.client_id = t.id)`, maxOAuthClients); err != nil {
				return err
			}
		}
		_, err := q.ExecContext(ctx, `INSERT INTO oauth_clients
			(id, name, metadata_url, redirect_uris, grant_types, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name, metadata_url = excluded.metadata_url,
			redirect_uris = excluded.redirect_uris, grant_types = excluded.grant_types,
			expires_at = CASE WHEN oauth_clients.expires_at > excluded.expires_at
				THEN oauth_clients.expires_at ELSE excluded.expires_at END`,
			client.ID, client.Name, client.MetadataURL, string(redirects), string(grants), s.db.TimeArg(now), s.db.TimeArg(client.ExpiresAt))
		if err != nil {
			return fmt.Errorf("identity: save OAuth client: %w", err)
		}
		return nil
	})
}

func validateOAuthRedirect(raw string) error {
	if len(raw) > 2048 || strings.ContainsAny(raw, "#*\\") || strings.ContainsFunc(raw, func(r rune) bool { return r <= 32 || r == 127 }) {
		return invalid("redirect_uris", "each URI must be at most 2048 bytes and contain no fragment")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || !validOAuthHost(u.Hostname()) || u.User != nil ||
		strings.Contains(u.Hostname(), ":") && !strings.HasPrefix(u.Host, "[") {
		return invalid("redirect_uris", "must contain absolute HTTPS or HTTP loopback URIs without credentials")
	}
	if strings.HasSuffix(u.Host, ":") {
		return invalid("redirect_uris", "URI port must be between 1 and 65535")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return invalid("redirect_uris", "URI port must be between 1 and 65535")
		}
	}
	if u.Scheme == "https" {
		return nil
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || err == nil && ip.IsLoopback()) {
		return nil
	}
	return invalid("redirect_uris", "must use HTTPS or HTTP with localhost or a loopback IP address")
}

func validOAuthHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == "" && !ip.Is4In6()
	}
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if c != '-' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
				return false
			}
		}
	}
	return true
}

// OAuthClient is an authentication lookup; it has no acting user.
func (s *Service) OAuthClient(ctx context.Context, id string) (OAuthClient, error) {
	var client OAuthClient
	var redirects, grants []byte
	err := s.oauthQuery(ctx).QueryRowContext(ctx, `SELECT id, name, metadata_url, redirect_uris, grant_types, created_at, expires_at
		FROM oauth_clients WHERE id = $1 AND expires_at > $2`, id, s.db.TimeArg(s.clock())).Scan(
		&client.ID, &client.Name, &client.MetadataURL, &redirects, &grants, store.ScanTime(&client.CreatedAt), store.ScanTime(&client.ExpiresAt))
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthClient{}, ErrNotFound
	}
	if err != nil {
		return OAuthClient{}, fmt.Errorf("identity: get OAuth client: %w", err)
	}
	if err := json.Unmarshal(redirects, &client.RedirectURIs); err != nil {
		return OAuthClient{}, fmt.Errorf("identity: decode OAuth redirects: %w", err)
	}
	if err := json.Unmarshal(grants, &client.GrantTypes); err != nil {
		return OAuthClient{}, fmt.Errorf("identity: decode OAuth grants: %w", err)
	}
	return client, nil
}
