package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/store"
)

// Target is where a Sender delivers: a subscription's endpoint and keys.
type Target struct {
	Endpoint string
	P256dh   string
	Auth     string
}

// Outcome is a push service's answer to one send.
type Outcome int

const (
	// Delivered: accepted by the push service.
	Delivered Outcome = iota
	// Gone: the subscription no longer exists; the device is forgotten.
	Gone
	// Rejected: this message will never be accepted; it is dropped.
	Rejected
	// Retry: a transient failure; the message is tried again later.
	Retry
)

// Result is a Sender's answer. RetryAfter, when set, is the earliest time
// to try again.
type Result struct {
	Outcome    Outcome
	RetryAfter time.Duration
}

// Sender delivers an encrypted message to a target (internal/webpush via
// the composition root).
type Sender interface {
	Send(ctx context.Context, t Target, payload []byte) (Result, error)
}

const (
	backoffBase = 30 * time.Second
	backoffMax  = time.Hour
)

// DeliveryArgs is one queued notification for one device.
type DeliveryArgs struct {
	SubscriptionID string          `json:"subscription_id"`
	Payload        json.RawMessage `json:"payload"`
	// ExpiresAt ends retries: a notification still undelivered then is
	// dropped (JobTTL after it was queued).
	ExpiresAt time.Time `json:"expires_at"`
	// TeamID is set on a teammate's notification: delivery rechecks that the
	// device's user is still an enabled member of the team with team
	// publishes on. Empty for the author's own notifications.
	TeamID string `json:"team_id,omitempty"`
}

// Kind names delivery jobs.
func (DeliveryArgs) Kind() string { return "push_deliver" }

var (
	errExpired  = errors.New("notify: notification expired before delivery")
	errRejected = errors.New("notify: push service rejected the notification")
)

// RegisterDelivery adds the worker that sends queued notifications with
// sender to the service's queue, Options.Concurrency sends at a time. Call
// it before the queue starts.
func (s *Service) RegisterDelivery(sender Sender) {
	jobs.Register(s.jobs, s.DeliveryWorker(sender), jobs.WorkerOptions{Concurrency: s.concurrency})
}

// DeliveryWorker sends one queued notification and records the outcome:
// delivered marks the device's last success, gone forgets the device,
// rejected drops the message, and a transient failure retries after
// 30s, 1m, 2m, … (capped at an hour, never before the push service's
// Retry-After) until the message expires. A notification interrupted by
// shutdown goes back to the queue at once.
func (s *Service) DeliveryWorker(sender Sender) jobs.Worker[DeliveryArgs] {
	return deliveryWorker{s: s, sender: sender}
}

type deliveryWorker struct {
	s      *Service
	sender Sender
}

func (w deliveryWorker) Work(ctx context.Context, job *jobs.Job[DeliveryArgs]) error {
	s, a := w.s, job.Args
	if !s.clock().Before(a.ExpiresAt) {
		s.logger.WarnContext(ctx, "notification not delivered before it expired", "device", a.SubscriptionID, "attempts", job.Retries)
		return jobs.Cancel(errExpired)
	}
	var t Target
	var row *sql.Row
	if a.TeamID == "" {
		row = s.db.Read.QueryRowContext(ctx, `SELECT endpoint, p256dh, auth FROM push_subscriptions WHERE id = $1`, a.SubscriptionID)
	} else {
		if !s.teams {
			return nil // teams were turned off since: team notifications are dormant
		}
		// Removal does not end sessions, so this is what stops a removed
		// member's queued notifications.
		row = s.db.Read.QueryRowContext(ctx, `SELECT ps.endpoint, ps.p256dh, ps.auth FROM push_subscriptions ps
			JOIN users u ON u.id = ps.user_id AND u.disabled_at IS NULL
			WHERE ps.id = $1 AND `+teamMember("$2", "ps.user_id")+` AND `+publishPushOn("$2", "ps.user_id"),
			a.SubscriptionID, a.TeamID)
	}
	err := row.Scan(&t.Endpoint, &t.P256dh, &t.Auth)
	if errors.Is(err, sql.ErrNoRows) {
		// The device was turned off or forgotten, or the teammate was
		// removed, disabled or opted out: nothing to send.
		return nil
	}
	if err != nil {
		return fmt.Errorf("notify: read subscription: %w", err)
	}
	res, sendErr := w.sender.Send(ctx, t, a.Payload)
	if ctx.Err() != nil {
		return jobs.RetryIn(0) // shutting down: the message stays queued
	}
	now := s.clock()
	switch res.Outcome {
	case Delivered:
		return s.write(ctx, func(tx *store.WriteTx) error {
			_, err := tx.ExecContext(ctx, `UPDATE push_subscriptions SET last_success_at = $1 WHERE id = $2`, s.db.TimeArg(now), a.SubscriptionID)
			return err
		})
	case Gone:
		s.logger.InfoContext(ctx, "push subscription gone; forgetting device", "device", a.SubscriptionID)
		return s.write(ctx, func(tx *store.WriteTx) error {
			_, err := tx.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = $1`, a.SubscriptionID)
			return err
		})
	case Rejected:
		s.logger.WarnContext(ctx, "push service rejected notification; dropping it", "device", a.SubscriptionID, "err", sendErr)
		return jobs.Cancel(errors.Join(errRejected, sendErr))
	default:
		attempts := job.Retries + 1
		next := now.Add(max(res.RetryAfter, backoff(attempts)))
		if !next.Before(a.ExpiresAt) {
			s.logger.WarnContext(ctx, "notification not delivered before it expired", "device", a.SubscriptionID, "attempts", attempts, "err", sendErr)
			return jobs.Cancel(errors.Join(errExpired, sendErr))
		}
		s.logger.InfoContext(ctx, "notification delivery failed; will retry", "device", a.SubscriptionID, "attempts", attempts, "err", sendErr)
		return jobs.RetryIn(next.Sub(now))
	}
}

func (s *Service) write(ctx context.Context, fn func(*store.WriteTx) error) error {
	if err := s.db.Tx(ctx, fn); err != nil {
		return fmt.Errorf("notify: record delivery: %w", err)
	}
	return nil
}

// backoff is 30s, 1m, 2m, … capped at an hour.
func backoff(attempts int) time.Duration {
	d := backoffBase
	for i := 1; i < attempts && d < backoffMax; i++ {
		d *= 2
	}
	return min(d, backoffMax)
}
