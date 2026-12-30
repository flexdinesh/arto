package notify_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

// desktop is a stand-in desktop app.
type desktop struct {
	mu         sync.Mutex
	permission notify.DesktopPermission
	permErr    error
	showErr    error
	shown      []notify.DesktopNotice
	clears     int
}

func (d *desktop) Permission(context.Context) (notify.DesktopPermission, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.permission, d.permErr
}

func (d *desktop) Show(_ context.Context, n notify.DesktopNotice) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.shown = append(d.shown, n)
	return d.showErr
}

func (d *desktop) Clear(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clears++
	return nil
}

func (d *desktop) set(p notify.DesktopPermission) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.permission = p
}

func (d *desktop) notices() []notify.DesktopNotice {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]notify.DesktopNotice(nil), d.shown...)
}

type nativeFixture struct {
	env     *testkit.Env
	native  *notify.Native
	desktop *desktop
	owner   string
}

// newNativeFixture is a local installation (on env's engine) with desktop
// notices over an allowing desktop, the preference off.
func newNativeFixture(t *testing.T, env *testkit.Env) *nativeFixture {
	t.Helper()
	owner, err := env.DB.BootstrapLocal(t.Context(), func(*store.WriteTx, store.LocalOwner) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{permission: notify.DesktopAllowed}
	return &nativeFixture{
		env: env, desktop: d, owner: owner.ID,
		native: notify.NewNative(env.DB, notify.NativeOptions{Jobs: env.Jobs, Desktop: d, Now: env.Clock.Now}),
	}
}

func (f *nativeFixture) setEnabled(t *testing.T, on bool) {
	t.Helper()
	if err := f.native.SetEnabled(t.Context(), on); err != nil {
		t.Fatal(err)
	}
}

func (f *nativeFixture) enabled(t *testing.T) bool {
	t.Helper()
	on, err := f.native.Enabled(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return on
}

func (f *nativeFixture) publish(t *testing.T, ownerID, id, via string) {
	t.Helper()
	err := f.env.DB.Tx(t.Context(), func(tx *store.WriteTx) error {
		return f.native.PostPublishedTx(t.Context(), tx, notify.Post{AuthorID: ownerID, ID: id, Via: via, Title: "Artifact " + id})
	})
	if err != nil {
		t.Fatal(err)
	}
}

// queued maps each native_notice job's post id to its max attempts.
func (f *nativeFixture) queued(t *testing.T) map[string]int {
	t.Helper()
	postID := `args->>'post_id'`
	if f.env.Engine == "sqlite" {
		postID = `json_extract(args, '$.post_id')` // River stores SQLite args as JSONB
	}
	rows, err := f.env.DB.Read.QueryContext(t.Context(), `SELECT `+postID+`, max_attempts FROM river_job WHERE kind = 'native_notice'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var maxAttempts int
		if err := rows.Scan(&id, &maxAttempts); err != nil {
			t.Fatal(err)
		}
		out[id] = maxAttempts
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNativeNoticeIsQueuedOnlyForAgentPublishesWhileOn(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		f := newNativeFixture(t, env)
		other := env.LocalOwner(t, "other", "Other")

		f.publish(t, f.owner, "off", "cli")
		f.setEnabled(t, true)
		f.publish(t, f.owner, "web", "web")
		f.publish(t, f.owner, "token", "pat:x")
		f.publish(t, other.ID, "others", "cli")
		abort := errors.New("publish rolled back")
		if err := env.DB.Tx(t.Context(), func(tx *store.WriteTx) error {
			if err := f.native.PostPublishedTx(t.Context(), tx, notify.Post{AuthorID: f.owner, ID: "rolledback", Via: "cli"}); err != nil {
				return err
			}
			return abort
		}); !errors.Is(err, abort) {
			t.Fatalf("Tx = %v", err)
		}
		if got := f.queued(t); len(got) != 0 {
			t.Fatalf("queued %v; want none", got)
		}

		f.publish(t, f.owner, "cli", "cli")
		f.publish(t, f.owner, "mcp", "mcp")
		// At most once: a notice gets one attempt.
		if got := f.queued(t); len(got) != 2 || got["cli"] != 1 || got["mcp"] != 1 {
			t.Fatalf("queued %v; want cli and mcp with one attempt each", got)
		}
	})
}

// notice is a native_notice job for post id, queued now.
func (f *nativeFixture) notice(id, title string) *jobs.Job[notify.NoticeArgs] {
	return &jobs.Job[notify.NoticeArgs]{Attempt: 1, Args: notify.NoticeArgs{
		PostID: id, Title: title, ExpiresAt: f.env.Clock.Now().Add(notify.NoticeLifetime),
	}}
}

func TestNativeWorker(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		f := newNativeFixture(t, env)
		w := f.native.Worker()
		work := func(j *jobs.Job[notify.NoticeArgs]) error { return w.Work(t.Context(), j) }

		// Off now: dropped, even though it was queued while on.
		if err := work(f.notice("a", "A")); !jobs.IsCancel(err) {
			t.Fatalf("preference off: %v, want cancel", err)
		}
		f.setEnabled(t, true)

		// Older than five minutes: dropped.
		old := f.notice("old", "Old")
		env.Clock.Advance(notify.NoticeLifetime)
		if err := work(old); !jobs.IsCancel(err) {
			t.Fatalf("expired: %v, want cancel", err)
		}

		// The desktop cannot answer: asks again in five seconds.
		f.desktop.set(notify.DesktopUnavailable)
		if d, ok := jobs.RetryDelay(work(f.notice("b", "B"))); !ok || d != 5*time.Second {
			t.Fatalf("unavailable: retry %v %v, want 5s", d, ok)
		}

		// Permitted: shown once, a titleless post as "Untitled artifact".
		f.desktop.set(notify.DesktopAllowed)
		if err := work(f.notice("b", "B")); err != nil {
			t.Fatal(err)
		}
		if err := work(f.notice("c", "")); err != nil {
			t.Fatal(err)
		}
		want := []notify.DesktopNotice{{PostID: "b", Title: "B"}, {PostID: "c", Title: "Untitled artifact"}}
		if got := f.desktop.notices(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("shown %v, want %v", got, want)
		}

		// A failed show ends the notice: it may have been shown.
		f.desktop.mu.Lock()
		f.desktop.showErr = errors.New("desktop gone")
		f.desktop.mu.Unlock()
		if err := work(f.notice("d", "D")); !jobs.IsCancel(err) {
			t.Fatalf("show failed: %v, want cancel", err)
		}

		// Revoked permission turns the preference off and clears notices.
		f.desktop.set(notify.DesktopRevoked)
		clears := f.desktop.clears
		if err := work(f.notice("e", "E")); !jobs.IsCancel(err) {
			t.Fatalf("revoked: %v, want cancel", err)
		}
		if f.enabled(t) || f.desktop.clears != clears+1 {
			t.Fatalf("revoked: enabled %v, clears %d", f.enabled(t), f.desktop.clears-clears)
		}
		if n := len(f.desktop.notices()); n != 3 {
			t.Fatalf("shown %d notices, want 3", n)
		}
	})
}

// A queued notice runs on the job queue and is shown exactly once.
func TestNativeNoticeIsShownOnceFromTheQueue(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		f := newNativeFixture(t, env)
		f.setEnabled(t, true)
		f.native.RegisterWorker()
		f.publish(t, f.owner, "post", "mcp")
		if err := env.Jobs.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(15 * time.Second)
		for {
			var open int
			if err := env.DB.Read.QueryRowContext(t.Context(), `SELECT count(*) FROM river_job
				WHERE kind = 'native_notice' AND state NOT IN ('completed', 'cancelled', 'discarded')`).Scan(&open); err != nil {
				t.Fatal(err)
			}
			if open == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for the notice")
			}
			time.Sleep(20 * time.Millisecond)
		}
		if got := f.desktop.notices(); len(got) != 1 || got[0] != (notify.DesktopNotice{PostID: "post", Title: "Artifact post"}) {
			t.Fatalf("shown %v", got)
		}
	})
}
