package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// EnsureKeys returns the instance's VAPID keys, creating them with generate
// on first use. The keys are never rotated: every subscription is bound to
// the public key.
func (s *Service) EnsureKeys(ctx context.Context, generate func() (Keys, error)) (Keys, error) {
	var k Keys
	err := s.db.Read.QueryRowContext(ctx, `SELECT public_key, private_key FROM push_keys WHERE id = 1`).Scan(&k.Public, &k.Private)
	if err == nil {
		return k, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Keys{}, fmt.Errorf("notify: read keys: %w", err)
	}
	gen, err := generate()
	if err != nil {
		return Keys{}, err
	}
	err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO push_keys (id, public_key, private_key, created_at) VALUES (1, $1, $2, $3)
			ON CONFLICT (id) DO NOTHING`, gen.Public, gen.Private, s.db.TimeArg(s.clock())); err != nil {
			return fmt.Errorf("notify: store keys: %w", err)
		}
		return tx.QueryRowContext(ctx, `SELECT public_key, private_key FROM push_keys WHERE id = 1`).Scan(&k.Public, &k.Private)
	})
	if err != nil {
		return Keys{}, err
	}
	return k, nil
}

// SubscribeInput is a browser's PushSubscription for the user's current
// session (SessionKey: identity.SessionKey of the session token).
type SubscribeInput struct {
	UserID     string
	SessionKey []byte
	Endpoint   string
	P256dh     string
	Auth       string
	UserAgent  string
}

// Subscribe turns notifications on for the session's browser. Subscribing
// the same endpoint again updates it; an endpoint another user had (the same
// browser, signed in as someone else before) moves to this user and loses
// anything still queued for the previous one.
func (s *Service) Subscribe(ctx context.Context, in SubscribeInput) (Device, error) {
	if err := requireUser(in.UserID); err != nil {
		return Device{}, err
	}
	if err := requireSession(in.SessionKey); err != nil {
		return Device{}, err
	}
	if err := s.validEndpoint(in.Endpoint); err != nil {
		return Device{}, err
	}
	if err := validKey("p256dh", in.P256dh, 65, 0x04); err != nil {
		return Device{}, err
	}
	if err := validKey("auth", in.Auth, 16, 0); err != nil {
		return Device{}, err
	}
	now := s.clock()
	label := DeviceLabel(in.UserAgent)
	var d Device
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE token_hash = $1 AND user_id = $2 AND expires_at > $3`,
			in.SessionKey, in.UserID, s.db.TimeArg(now)).Scan(&n); err != nil {
			return fmt.Errorf("notify: check session: %w", err)
		}
		if n == 0 {
			return invalid("session", "has ended; sign in again")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1 AND user_id <> $2`,
			in.Endpoint, in.UserID); err != nil {
			return fmt.Errorf("notify: release endpoint: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO push_subscriptions (id, user_id, session_hash, endpoint, p256dh, auth, label, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (endpoint) DO UPDATE SET session_hash = excluded.session_hash,
				p256dh = excluded.p256dh, auth = excluded.auth, label = excluded.label`,
			s.newID(), in.UserID, in.SessionKey, in.Endpoint, in.P256dh, in.Auth, label, s.db.TimeArg(now)); err != nil {
			return fmt.Errorf("notify: subscribe: %w", err)
		}
		row := tx.QueryRowContext(ctx, `SELECT `+deviceColumns+` FROM push_subscriptions ps WHERE ps.endpoint = $2`,
			in.SessionKey, in.Endpoint)
		var err error
		d, err = scanDevice(row)
		return err
	})
	if err != nil {
		return Device{}, err
	}
	return d, nil
}

// Unsubscribe turns notifications off for the user's browser at endpoint.
// An unknown endpoint is not an error: the browser is already off.
func (s *Service) Unsubscribe(ctx context.Context, userID, endpoint string) error {
	if err := requireUser(userID); err != nil {
		return err
	}
	if _, err := s.db.Write.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`,
		userID, endpoint); err != nil {
		return fmt.Errorf("notify: unsubscribe: %w", err)
	}
	return nil
}

// Device is a browser that gets the user's notifications. Current marks the
// device of the session that asked.
type Device struct {
	ID            string
	Label         string
	CreatedAt     time.Time
	LastSuccessAt time.Time // zero if nothing was delivered yet
	Current       bool
}

// deviceColumns marks the device of the session key bound to $1.
const deviceColumns = `ps.id, ps.label, ps.created_at, ps.last_success_at, coalesce(ps.session_hash = $1, false)`

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	if err := row.Scan(&d.ID, &d.Label, store.ScanTime(&d.CreatedAt), store.ScanTime(&d.LastSuccessAt), &d.Current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Device{}, ErrNotFound
		}
		return Device{}, fmt.Errorf("notify: scan device: %w", err)
	}
	return d, nil
}

// live joins a subscription to its session and owner: only a device whose
// session is unexpired (at the time bound to now, e.g. "$2") and whose owner
// is enabled gets notifications.
func live(now string) string {
	return `FROM push_subscriptions ps
	JOIN sessions s ON s.token_hash = ps.session_hash
	JOIN users u ON u.id = ps.user_id
	WHERE s.expires_at > ` + now + ` AND u.disabled_at IS NULL`
}

// Devices lists the user's devices that get notifications, the current
// session's first, then newest first.
func (s *Service) Devices(ctx context.Context, userID string, sessionKey []byte) ([]Device, error) {
	if err := requireUser(userID); err != nil {
		return nil, err
	}
	rows, err := s.db.Read.QueryContext(ctx, `SELECT `+deviceColumns+` `+live("$2")+` AND ps.user_id = $3
		ORDER BY coalesce(ps.session_hash = $1, false) DESC, ps.created_at DESC, ps.id`,
		sessionKey, s.db.TimeArg(s.clock()), userID)
	if err != nil {
		return nil, fmt.Errorf("notify: list devices: %w", err)
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notify: list devices: %w", err)
	}
	return out, nil
}

// RemoveDevice stops notifications to one of the user's devices. Another
// user's device is ErrNotFound.
func (s *Service) RemoveDevice(ctx context.Context, userID, id string) error {
	if err := requireUser(userID); err != nil {
		return err
	}
	res, err := s.db.Write.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("notify: remove device: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("notify: remove device: %w", err)
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// message is the JSON the service worker shows (internal/ui sw.js).
type message struct {
	Type  string `json:"type"`
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

// Post is a newly published post as notifications describe it: its author
// and team, and URL its same-origin path. TeamVisible marks a team or link
// post: with teams on, its first publish also notifies TeamID's other
// members.
type Post struct {
	AuthorID    string
	TeamID      string
	ID          string
	Via         string
	Title       string
	Excerpt     string
	URL         string
	TeamVisible bool
}

// postMessage is the author's notification about p: its title (else its
// excerpt, else "New artifact") and excerpt.
func postMessage(p Post) message {
	m := message{Type: "post", Title: truncate(p.Title, titleRunes), Body: truncate(p.Excerpt, bodyRunes), URL: p.URL}
	if m.Title == "" {
		m.Title, m.Body = truncate(p.Excerpt, titleRunes), ""
	}
	if m.Title == "" {
		m.Title = "New artifact"
	}
	return m
}

// PostPublishedTx queues, in tx (the transaction that first publishes p), a
// notification about p to each of its author's live devices: the deliveries
// exist exactly when the publish commits. A post the author published in
// the browser (Via "web") does not notify the author: they already know.
// With teams on, a team-visible post also notifies the post team's other
// members whatever the via (the author knew, teammates did not).
func (s *Service) PostPublishedTx(ctx context.Context, tx *store.WriteTx, p Post) error {
	if err := requireUser(p.AuthorID); err != nil {
		return err
	}
	if p.TeamVisible {
		if err := requireTeam(p.TeamID); err != nil {
			return err
		}
	}
	if p.Via != ViaWeb { // the author's own devices (ADR 0012)
		if _, err := s.enqueueTx(ctx, tx, postMessage(p), p.AuthorID, nil); err != nil {
			return err
		}
	}
	if !p.TeamVisible || !s.teams {
		return nil
	}
	return s.teamPublishedTx(ctx, tx, p)
}

// SendTest queues a test notification to the current session's device. It
// returns ErrNotFound when this device does not get notifications.
func (s *Service) SendTest(ctx context.Context, userID string, sessionKey []byte) error {
	if err := requireUser(userID); err != nil {
		return err
	}
	if err := requireSession(sessionKey); err != nil {
		return err
	}
	var n int64
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		var err error
		n, err = s.enqueueTx(ctx, tx, message{
			Type: "test", Title: "Notifications are on",
			Body: "You’ll get one when an agent publishes an artifact.", URL: "/settings/notifications",
		}, userID, sessionKey)
		return err
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// enqueueTx queues m in tx for the user's live devices (only the session's
// when sessionKey is set): one delivery job per device.
func (s *Service) enqueueTx(ctx context.Context, tx *store.WriteTx, m message, userID string, sessionKey []byte) (int64, error) {
	payload, err := json.Marshal(m)
	if err != nil {
		return 0, fmt.Errorf("notify: encode message: %w", err)
	}
	now := s.clock()
	q := `SELECT ps.id ` + live("$1") + ` AND ps.user_id = $2`
	args := []any{s.db.TimeArg(now), userID}
	if sessionKey != nil {
		q += ` AND ps.session_hash = $3`
		args = append(args, sessionKey)
	}
	ids, err := subscriptionIDs(ctx, tx, q, args)
	if err != nil {
		return 0, fmt.Errorf("notify: enqueue: %w", err)
	}
	if err := s.enqueueIDs(ctx, tx, ids, payload, now, ""); err != nil {
		return 0, err
	}
	return int64(len(ids)), nil
}

// enqueueIDs queues payload in tx for each subscription id: one delivery
// job per device, expiring JobTTL after now. teamID is set only on a
// teammate's notification (the worker rechecks membership).
func (s *Service) enqueueIDs(ctx context.Context, tx *store.WriteTx, ids []string, payload []byte, now time.Time, teamID string) error {
	for _, id := range ids {
		a := DeliveryArgs{SubscriptionID: id, Payload: payload, ExpiresAt: now.Add(JobTTL), TeamID: teamID}
		if err := s.jobs.EnqueueTx(ctx, tx, a, nil); err != nil {
			return fmt.Errorf("notify: enqueue: %w", err)
		}
	}
	return nil
}

func subscriptionIDs(ctx context.Context, tx *store.WriteTx, q string, args []any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
