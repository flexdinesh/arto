package app

import (
	"context"
	"strings"

	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/webpush"
)

// pushSender delivers notify's messages with the Web Push client.
type pushSender struct{ c *webpush.Client }

// newPushSender signs with the instance's VAPID keys. Push services want a
// contact: the site's https URL, or a placeholder address in development.
func newPushSender(baseURL string, keys notify.Keys) pushSender {
	subscriber := baseURL
	if !strings.HasPrefix(baseURL, "https:") {
		subscriber = "arto@localhost"
	}
	return pushSender{webpush.New(webpush.Options{
		Keys: webpush.Keys{Public: keys.Public, Private: keys.Private}, Subscriber: subscriber, TTL: notify.JobTTL,
	})}
}

func (s pushSender) Send(ctx context.Context, t notify.Target, payload []byte) (notify.Result, error) {
	res, err := s.c.Send(ctx, webpush.Subscription{Endpoint: t.Endpoint, P256dh: t.P256dh, Auth: t.Auth}, payload)
	out := notify.Result{RetryAfter: res.RetryAfter}
	switch res.Outcome {
	case webpush.Delivered:
		out.Outcome = notify.Delivered
	case webpush.Gone:
		out.Outcome = notify.Gone
	case webpush.Rejected:
		out.Outcome = notify.Rejected
	default:
		out.Outcome = notify.Retry
	}
	return out, err
}

func generatePushKeys() (notify.Keys, error) {
	k, err := webpush.GenerateKeys()
	return notify.Keys{Public: k.Public, Private: k.Private}, err
}

// publishEvents passes posts' first publishes to a notify channel (Web
// Push deployed, desktop notices local) inside the publish transaction.
// The post is as the publishing write committed it, so a later visibility
// raise never arrives here; notify gates team fan-out on [teams].
type publishEvents func(context.Context, *store.WriteTx, notify.Post) error

func (f publishEvents) FirstPublishedTx(ctx context.Context, tx *store.WriteTx, e posts.FirstPublished) error {
	p := e.Post
	return f(ctx, tx, notify.Post{
		AuthorID: e.AuthorID, TeamID: e.TeamID, ID: p.ID, Via: e.Via, Title: p.Title, Excerpt: p.Excerpt(),
		URL: linkpreview.PostPath(p), TeamVisible: p.IsTeam() || p.IsLink(),
	})
}

// memberContent lets identity delete a removed member's private posts in
// the removal transaction (identity.Options.MemberContent).
type memberContent struct{ posts *posts.Service }

func (m memberContent) DeletePrivateByAuthorTx(ctx context.Context, tx *store.WriteTx, teamID, actorID, authorID string) (int, error) {
	return m.posts.DeletePrivateByAuthorTx(ctx, tx, posts.Actor{UserID: actorID, TeamID: teamID}, authorID)
}
