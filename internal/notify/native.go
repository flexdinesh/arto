package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/store"
)

// Desktop notices: a local installation's opt-in notifications, shown by the
// installed desktop app when an agent first publishes one of the owner's
// posts (ADR 0030). Each is a native_notice job enqueued in the publish
// transaction and shown at most once, within NoticeLifetime.

const (
	// NoticeLifetime is how long a desktop notice may wait to be shown.
	NoticeLifetime = 5 * time.Minute
	// noticeRetry is how often a notice asks again while the desktop cannot
	// answer.
	noticeRetry = 5 * time.Second
	// desktopTimeout bounds one call to the desktop.
	desktopTimeout = 3 * time.Second
	untitledNotice = "Untitled artifact"
)

// DesktopPermission is whether the desktop shows notices now.
type DesktopPermission int

const (
	// DesktopUnavailable: no notification service answered; ask again later.
	DesktopUnavailable DesktopPermission = iota
	// DesktopRevoked: the user denied notices or must be asked again; the
	// preference turns off.
	DesktopRevoked
	// DesktopAllowed: notices are shown.
	DesktopAllowed
)

// DesktopNotice is what the desktop shows: the post's title, opening the
// post when clicked.
type DesktopNotice struct {
	PostID, Title string
}

// Desktop shows notices through the installed desktop app (internal/
// desktopnotify via the composition root).
type Desktop interface {
	Permission(context.Context) (DesktopPermission, error)
	Show(context.Context, DesktopNotice) error
	// Clear removes notices already shown.
	Clear(context.Context) error
}

// NativeOptions configures a Native. Jobs and Desktop are required; zero
// values elsewhere use real time and a discarding logger.
type NativeOptions struct {
	Jobs    *jobs.Queue
	Desktop Desktop
	Now     func() time.Time
	Logger  *slog.Logger
}

// Native is the local installation's desktop notices: the owner's
// preference, the notices first publishes enqueue and their worker. It is
// safe for concurrent use.
type Native struct {
	db      *store.DB
	jobs    *jobs.Queue
	desktop Desktop
	now     func() time.Time
	logger  *slog.Logger

	// mu serializes showing a notice with preference changes, so a notice
	// is never shown after the preference turned off and its notices were
	// cleared. Local mode is one process.
	mu sync.Mutex
}

// NewNative returns desktop notices over db.
func NewNative(db *store.DB, opts NativeOptions) *Native {
	n := &Native{db: db, jobs: opts.Jobs, desktop: opts.Desktop, now: opts.Now, logger: opts.Logger}
	if n.now == nil {
		n.now = time.Now
	}
	if n.logger == nil {
		n.logger = slog.New(slog.DiscardHandler)
	}
	return n
}

// NoticeArgs is one queued desktop notice.
type NoticeArgs struct {
	PostID string `json:"post_id"`
	Title  string `json:"title"`
	// ExpiresAt ends the notice unshown (NoticeLifetime after the publish).
	ExpiresAt time.Time `json:"expires_at"`
}

// Kind names desktop notice jobs.
func (NoticeArgs) Kind() string { return "native_notice" }

var (
	errNoticeOff     = errors.New("notify: desktop notices are off")
	errNoticeExpired = errors.New("notify: desktop notice expired before it was shown")
	errNoticeRevoked = errors.New("notify: desktop notification permission was revoked")
)

// agentPublish reports a publish by a trusted local agent: the CLI, or the
// local MCP adapter (stdio). The adapters assign via, never the tool.
func agentPublish(via string) bool { return via == "cli" || via == "mcp" }

// PostPublishedTx queues, in tx (the transaction that first publishes p), a
// desktop notice about p when an agent published it (Via "cli" or "mcp"),
// its author is the installation's owner and the preference is on. The preference
// is read in tx, so turning it off cannot race a publish into a later
// opt-in.
func (n *Native) PostPublishedTx(ctx context.Context, tx *store.WriteTx, p Post) error {
	if err := requireUser(p.AuthorID); err != nil {
		return err
	}
	if !agentPublish(p.Via) {
		return nil
	}
	var on int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM installation i, native_publish_preferences p
		WHERE i.id = 1 AND i.owner_id = $1 AND p.id = 1 AND p.enabled`, p.AuthorID).Scan(&on); err != nil {
		return fmt.Errorf("notify: read desktop notice preference: %w", err)
	}
	if on == 0 {
		return nil
	}
	a := NoticeArgs{PostID: p.ID, Title: p.Title, ExpiresAt: n.clock().Add(NoticeLifetime)}
	// At most once: a failed or interrupted show is never retried.
	if err := n.jobs.EnqueueTx(ctx, tx, a, &jobs.EnqueueOptions{MaxAttempts: 1}); err != nil {
		return fmt.Errorf("notify: enqueue desktop notice: %w", err)
	}
	return nil
}

func (n *Native) clock() time.Time { return n.now().UTC().Truncate(time.Microsecond) }

// Enabled reports whether the owner turned desktop notices on.
func (n *Native) Enabled(ctx context.Context) (bool, error) {
	var enabled bool
	if err := n.db.Read.QueryRowContext(ctx, `SELECT enabled FROM native_publish_preferences WHERE id = 1`).Scan(&enabled); err != nil {
		return false, fmt.Errorf("notify: read desktop notice preference: %w", err)
	}
	return enabled, nil
}

// SetEnabled turns desktop notices on or off. Turning them off clears the
// notices shown; queued ones are dropped when they come up.
func (n *Native) SetEnabled(ctx context.Context, enabled bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.setEnabled(ctx, enabled)
}

func (n *Native) setEnabled(ctx context.Context, enabled bool) error {
	if _, err := n.db.Write.ExecContext(ctx, `UPDATE native_publish_preferences SET enabled = $1 WHERE id = 1`, enabled); err != nil {
		return fmt.Errorf("notify: set desktop notice preference: %w", err)
	}
	if !enabled && n.desktop != nil {
		ctx, cancel := context.WithTimeout(ctx, desktopTimeout)
		defer cancel()
		if err := n.desktop.Clear(ctx); err != nil {
			n.logger.WarnContext(ctx, "clear desktop notices", "err", err)
		}
	}
	return nil
}

// RegisterWorker adds the worker that shows queued notices on the desktop to
// the queue. Call it before the queue starts.
func (n *Native) RegisterWorker() {
	jobs.Register(n.jobs, n.Worker(), jobs.WorkerOptions{})
}

// Worker shows one queued notice: dropped when the preference is off now or
// the notice is older than NoticeLifetime; a revoked permission turns the
// preference off and drops it; while the desktop cannot answer it asks again
// every few seconds; otherwise it is shown once (titleless posts as
// "Untitled artifact"), and a failed show is not retried.
func (n *Native) Worker() jobs.Worker[NoticeArgs] { return nativeWorker{n} }

type nativeWorker struct{ n *Native }

func (w nativeWorker) Work(ctx context.Context, job *jobs.Job[NoticeArgs]) error {
	n, a := w.n, job.Args
	n.mu.Lock()
	defer n.mu.Unlock()
	enabled, err := n.Enabled(ctx)
	if err != nil {
		return jobs.Cancel(err)
	}
	if !enabled {
		return jobs.Cancel(errNoticeOff)
	}
	if !n.clock().Before(a.ExpiresAt) {
		return jobs.Cancel(errNoticeExpired)
	}
	switch n.permission(ctx) {
	case DesktopRevoked:
		if err := n.setEnabled(ctx, false); err != nil {
			return jobs.Cancel(errors.Join(errNoticeRevoked, err))
		}
		n.logger.InfoContext(ctx, "desktop notification permission revoked; turned desktop notices off")
		return jobs.Cancel(errNoticeRevoked)
	case DesktopAllowed:
	default:
		return jobs.RetryIn(noticeRetry)
	}
	title := a.Title
	if title == "" {
		title = untitledNotice
	}
	showCtx, cancel := context.WithTimeout(ctx, desktopTimeout)
	defer cancel()
	if err := n.desktop.Show(showCtx, DesktopNotice{PostID: a.PostID, Title: title}); err != nil {
		n.logger.WarnContext(ctx, "show desktop notice", "post", a.PostID, "err", err)
		return jobs.Cancel(fmt.Errorf("notify: show desktop notice: %w", err))
	}
	return nil
}

func (n *Native) permission(ctx context.Context) DesktopPermission {
	ctx, cancel := context.WithTimeout(ctx, desktopTimeout)
	defer cancel()
	p, err := n.desktop.Permission(ctx)
	if err != nil {
		n.logger.WarnContext(ctx, "check desktop notification permission", "err", err)
		return DesktopUnavailable
	}
	return p
}
