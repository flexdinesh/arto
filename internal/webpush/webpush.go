// Package webpush sends Web Push messages (RFC 8030) with VAPID (RFC 8292)
// and aes128gcm payload encryption (RFC 8291) through
// github.com/SherClockHolmes/webpush-go. It imports no arto package: it
// knows keys, subscriptions and bytes, not users or posts.
package webpush

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	lib "github.com/SherClockHolmes/webpush-go"
)

// Keys is a VAPID key pair, base64url encoded.
type Keys struct {
	Public  string
	Private string
}

// GenerateKeys returns a new VAPID key pair.
func GenerateKeys() (Keys, error) {
	priv, pub, err := lib.GenerateVAPIDKeys()
	if err != nil {
		return Keys{}, fmt.Errorf("webpush: generate keys: %w", err)
	}
	return Keys{Public: pub, Private: priv}, nil
}

// Subscription is a browser's PushSubscription: its endpoint and the
// base64url p256dh and auth keys.
type Subscription struct {
	Endpoint string
	P256dh   string
	Auth     string
}

// Outcome classifies a push service's answer.
type Outcome int

const (
	// Delivered: the push service accepted the message.
	Delivered Outcome = iota
	// Gone: the subscription no longer exists (404, 410); forget it.
	Gone
	// Rejected: this message will never be accepted (bad request, payload
	// too large, VAPID mismatch); drop it but keep the subscription.
	Rejected
	// Retry: a transient failure (rate limit, server error, network).
	Retry
)

// Result is the outcome of one Send. RetryAfter is the push service's
// Retry-After, zero when absent.
type Result struct {
	Outcome    Outcome
	Status     int
	RetryAfter time.Duration
}

// Options configures a Client. Subscriber is the VAPID contact: an https URL
// or an email address.
type Options struct {
	Keys       Keys
	Subscriber string
	// TTL is how long the push service keeps an undelivered message.
	TTL time.Duration
	// HTTPClient defaults to a client with a 10 second timeout that never
	// follows redirects.
	HTTPClient *http.Client
}

// Client sends Web Push messages. It is safe for concurrent use.
type Client struct {
	opts Options
}

// New returns a Client.
func New(opts Options) *Client {
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	if opts.TTL <= 0 {
		opts.TTL = 24 * time.Hour
	}
	return &Client{opts: opts}
}

// Send encrypts payload for sub and posts it to the subscription's push
// service. A transport failure is a Retry result with its error.
func (c *Client) Send(ctx context.Context, sub Subscription, payload []byte) (Result, error) {
	resp, err := lib.SendNotificationWithContext(ctx, payload, &lib.Subscription{
		Endpoint: sub.Endpoint,
		Keys:     lib.Keys{P256dh: sub.P256dh, Auth: sub.Auth},
	}, &lib.Options{
		HTTPClient:      c.opts.HTTPClient,
		Subscriber:      c.opts.Subscriber,
		TTL:             int(c.opts.TTL / time.Second),
		Urgency:         lib.UrgencyNormal,
		VAPIDPublicKey:  c.opts.Keys.Public,
		VAPIDPrivateKey: c.opts.Keys.Private,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Result{}, ctxErr
		}
		return Result{Outcome: Retry}, fmt.Errorf("webpush: send: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	res := Result{Status: resp.StatusCode, Outcome: classify(resp.StatusCode)}
	if res.Outcome == Retry {
		res.RetryAfter = retryAfter(resp.Header.Get("Retry-After"), time.Now())
	}
	if res.Outcome != Delivered {
		return res, fmt.Errorf("webpush: push service answered %d: %w", resp.StatusCode, errStatus)
	}
	return res, nil
}

var errStatus = errors.New("unexpected status")

func classify(status int) Outcome {
	switch {
	case status >= 200 && status < 300:
		return Delivered
	case status == http.StatusNotFound || status == http.StatusGone:
		return Gone
	case status == http.StatusTooManyRequests || status >= 500:
		return Retry
	default:
		return Rejected
	}
}

func retryAfter(v string, now time.Time) time.Duration {
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}
