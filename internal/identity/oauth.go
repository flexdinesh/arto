package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// ScopeMCP allows an access token to call the MCP endpoint.
const ScopeMCP = "mcp"

// OAuth lifetimes. The protocol adapter configures its credentials from
// these; identity enforces them on what it stores.
const (
	OAuthCodeTTL     = 5 * time.Minute
	OAuthAccessTTL   = 10 * time.Minute
	OAuthRefreshIdle = 30 * 24 * time.Hour
	// OAuthUnusedClientTTL is how long a registration waits for its first
	// connection. Anyone can register an app, so an unused one goes soon.
	OAuthUnusedClientTTL = 24 * time.Hour
	// OAuthAbsolute caps a connection's lifetime and the retention of a
	// client registration that has one.
	OAuthAbsolute   = 90 * 24 * time.Hour
	OAuthPendingTTL = 10 * time.Minute
)

const (
	maxOAuthClients     = 4096
	maxOAuthPending     = 1024
	maxOAuthConnections = 100
	maxOAuthSessions    = 100000
	maxOAuthSnapshot    = 32768
)

var (
	ErrOAuthUsed  = errors.New("identity: OAuth credential already used")
	ErrOAuthLimit = errors.New("identity: OAuth storage limit reached; expire or revoke existing entries first")
	ErrConflict   = errors.New("identity: record already exists")
)

// OAuthClient is an expiring public-client registration or metadata cache entry.
type OAuthClient struct {
	ID, Name, MetadataURL    string
	RedirectURIs, GrantTypes []string
	CreatedAt, ExpiresAt     time.Time
}

// OAuthConnection is a user's grant to one public client and MCP resource,
// acting in one team (TeamID, named TeamName). InTeam is true while the
// user is a member of that team and the team is active; otherwise the
// connection is kept but unusable.
type OAuthConnection struct {
	ID, UserID, TeamID, TeamName, ClientID, ClientName, Resource string
	Scopes                                                       []string
	CreatedAt, LastUsedAt, ExpiresAt                             time.Time
	AbsoluteExpiresAt, RevokedAt                                 time.Time
	InTeam                                                       bool
}

type OAuthSessionKind string

const (
	OAuthCode    OAuthSessionKind = "code"
	OAuthAccess  OAuthSessionKind = "access"
	OAuthRefresh OAuthSessionKind = "refresh"
	OAuthPKCE    OAuthSessionKind = "pkce"
)

// OAuthSession stores a hashed credential signature and sanitized adapter state.
// Data must never include bearer tokens, secrets, cookies, or full HTTP requests.
// TeamID is the connection's team: filled on lookup, never stored; on create
// it must match the connection's.
type OAuthSession struct {
	Kind                                                 OAuthSessionKind
	Signature, RequestID, ConnectionID, UserID, ClientID string
	TeamID                                               string
	Data                                                 []byte
	CreatedAt, ExpiresAt, RetainUntil, UsedAt            time.Time
}

// OAuthPending holds a short-lived authorization bound to a browser cookie hash.
// Data follows the same sanitized-snapshot contract as OAuthSession.Data.
type OAuthPending struct {
	ID, ClientID         string
	BrowserHash, Data    []byte
	CreatedAt, ExpiresAt time.Time
}

type oauthTxKey struct{}

type oauthTransaction struct {
	service *Service
	// tx reaches OAuth operations only as a querier (oauthQuery), never for
	// AfterCommit: a hook could outlive the replay ROLLBACK TO oauth_exchange.
	tx      *store.WriteTx
	replays map[string]struct{}
}

func (s *Service) oauthTransaction(ctx context.Context) *oauthTransaction {
	state, _ := ctx.Value(oauthTxKey{}).(*oauthTransaction)
	if state != nil && state.service == s {
		return state
	}
	return nil
}

func (s *Service) oauthQuery(ctx context.Context) querier {
	if state := s.oauthTransaction(ctx); state != nil {
		return state.tx
	}
	return s.db.Read
}

// ErrOAuthNestedWrite is returned by an identity write that cannot join an
// open OAuthTransaction (anything but the OAuth operations). It would run on
// another connection, outside the transaction: not atomic with it, and
// possibly waiting on rows the transaction has locked.
var ErrOAuthNestedWrite = errors.New("identity: write cannot run inside an OAuth transaction")

// ErrOAuthBusy is returned by OAuthTransaction when concurrent exchanges
// kept conflicting with it and it was rolled back each time. Nothing was
// stored; the client may retry.
var ErrOAuthBusy = errors.New("identity: OAuth exchange conflicted with a concurrent one; retry")

// writer returns the write pool for a statement outside a transaction. Every
// identity write goes through writer or tx, never s.db directly.
func (s *Service) writer(ctx context.Context) (querier, error) {
	if s.oauthTransaction(ctx) != nil {
		return nil, ErrOAuthNestedWrite
	}
	return s.db.Write, nil
}

func (s *Service) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	w, err := s.writer(ctx)
	if err != nil {
		return nil, err
	}
	return w.ExecContext(ctx, query, args...)
}

// tx runs fn in a write transaction; see writer.
func (s *Service) tx(ctx context.Context, fn func(*store.WriteTx) error) error {
	if s.oauthTransaction(ctx) != nil {
		return ErrOAuthNestedWrite
	}
	return s.db.Tx(ctx, fn)
}

// OAuthTransaction runs an entire protocol exchange in one serializable
// transaction. All OAuth calls using the callback context join it. Replay
// rolls issuance back to a savepoint, then commits only revocation, even when
// fn returns an error. When a concurrent exchange conflicts, the transaction
// rolls back and fn runs again, so a racing redemption sees the first one's
// result: fn must only touch the database and its own variables, and write
// any response after OAuthTransaction returns. ErrOAuthBusy means it kept
// conflicting.
func (s *Service) OAuthTransaction(ctx context.Context, fn func(context.Context) error) error {
	err := s.oauthOp(ctx, fn)
	if store.IsSerializationFailure(err) {
		return fmt.Errorf("%w: %w", ErrOAuthBusy, err)
	}
	return err
}

// oauthOp runs fn in the open OAuthTransaction, or else in its own one.
func (s *Service) oauthOp(ctx context.Context, fn func(context.Context) error) error {
	if s.oauthTransaction(ctx) != nil {
		return fn(ctx)
	}
	var outcome error
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		if _, err := tx.ExecContext(ctx, `SAVEPOINT oauth_exchange`); err != nil {
			return fmt.Errorf("identity: OAuth savepoint: %w", err)
		}
		state := &oauthTransaction{service: s, tx: tx, replays: make(map[string]struct{})}
		txctx := context.WithValue(ctx, oauthTxKey{}, state)
		outcome = fn(txctx)
		if len(state.replays) == 0 {
			return outcome
		}
		if _, err := tx.ExecContext(ctx, `ROLLBACK TO oauth_exchange`); err != nil {
			return fmt.Errorf("identity: OAuth rollback issuance: %w", err)
		}
		for id := range state.replays {
			if err := s.revokeOAuthConnection(ctx, tx, id, s.clock()); err != nil {
				return err
			}
		}
		if outcome == nil {
			outcome = ErrOAuthUsed
		}
		return nil
	})
	if err != nil {
		return err
	}
	return outcome
}

// OAuthHMACKey creates the persistent signing key once. No process cache is used.
func (s *Service) OAuthHMACKey(ctx context.Context) ([]byte, error) {
	var key []byte
	err := s.oauthOp(ctx, func(ctx context.Context) error {
		q := s.oauthQuery(ctx)
		candidate := make([]byte, 32)
		_, _ = rand.Read(candidate)
		if _, err := q.ExecContext(ctx, `INSERT INTO oauth_keys (id, hmac_key) VALUES (1, $1) ON CONFLICT (id) DO NOTHING`, candidate); err != nil {
			return fmt.Errorf("identity: create OAuth HMAC key: %w", err)
		}
		if err := q.QueryRowContext(ctx, `SELECT hmac_key FROM oauth_keys WHERE id = 1`).Scan(&key); err != nil {
			return fmt.Errorf("identity: read OAuth HMAC key: %w", err)
		}
		return nil
	})
	return key, err
}

func validOAuthScope(scopes []string) error {
	if len(scopes) != 1 || scopes[0] != ScopeMCP {
		return invalid("scope", "must contain exactly mcp")
	}
	return nil
}

func validOAuthString(field, value string, maxLen int) error {
	if value == "" || len(value) > maxLen {
		return invalid(field, fmt.Sprintf("must contain 1 to %d bytes", maxLen))
	}
	return nil
}

func oauthCapacity(ctx context.Context, q querier, query string, limit int) error {
	var count int
	if err := q.QueryRowContext(ctx, query).Scan(&count); err != nil {
		return fmt.Errorf("identity: count OAuth records: %w", err)
	}
	if count >= limit {
		return ErrOAuthLimit
	}
	return nil
}

// makeOAuthRoom deletes the oldest rows matching evictable until table is under
// limit, so anonymous requests filling it cannot shut others out.
// ErrOAuthLimit means every row left is in use.
func makeOAuthRoom(ctx context.Context, q querier, table, evictable string, limit int) error {
	var count int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&count); err != nil {
		return fmt.Errorf("identity: count %s: %w", table, err)
	}
	if count < limit {
		return nil
	}
	excess := count - limit + 1
	result, err := q.ExecContext(ctx, `DELETE FROM `+table+` WHERE id IN (
		SELECT t.id FROM `+table+` t WHERE `+evictable+` ORDER BY t.created_at, t.id LIMIT $1)`, excess)
	if err != nil {
		return fmt.Errorf("identity: evict from %s: %w", table, err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("identity: count evicted from %s: %w", table, err)
	} else if n < int64(excess) {
		return ErrOAuthLimit
	}
	return nil
}

// CleanupOAuth removes expired cache/pending/credential rows. Code and refresh
// records remain until absolute family expiry, whether used or still unused.
func (s *Service) CleanupOAuth(ctx context.Context) error {
	return s.oauthOp(ctx, func(ctx context.Context) error {
		return s.cleanupOAuth(ctx, s.oauthQuery(ctx), s.clock())
	})
}

func (s *Service) cleanupOAuth(ctx context.Context, q querier, now time.Time) error {
	for _, query := range []string{
		`DELETE FROM oauth_pending WHERE expires_at <= $1`,
		`DELETE FROM oauth_clients WHERE expires_at <= $1`,
		`DELETE FROM oauth_sessions WHERE retain_until <= $1`,
		`DELETE FROM oauth_consents WHERE expires_at <= $1`,
		`DELETE FROM oauth_connections WHERE absolute_expires_at <= $1`,
	} {
		if _, err := q.ExecContext(ctx, query, s.db.TimeArg(now)); err != nil {
			return fmt.Errorf("identity: clean expired OAuth records: %w", err)
		}
	}
	return nil
}
