package notify_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/webpush"
)

const chromeAndroid = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Mobile Safari/537.36"

// pushService is a stand-in browser push service: it answers each request
// with the next status (201 once they run out) and counts requests.
type pushService struct {
	srv      *httptest.Server
	mu       sync.Mutex
	statuses []int
	headers  map[string]string
	hits     map[string]int
}

func newPushService(t *testing.T) *pushService {
	t.Helper()
	p := &pushService{hits: map[string]int{}}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.hits[r.URL.Path]++
		for k, v := range p.headers {
			w.Header().Set(k, v)
		}
		status := http.StatusCreated
		if len(p.statuses) > 0 {
			status, p.statuses = p.statuses[0], p.statuses[1:]
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pushService) answer(headers map[string]string, statuses ...int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.statuses, p.headers = statuses, headers
}

func (p *pushService) count(path string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hits[path]
}

// sender is the real Web Push client behind notify.Sender (as app wires
// it), recording each plaintext payload it was asked to send.
type sender struct {
	c         *webpush.Client
	mu        sync.Mutex
	payloads  []string
	delivered int
}

func newSender(t *testing.T, p *pushService) *sender {
	t.Helper()
	keys, err := webpush.GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	return &sender{c: webpush.New(webpush.Options{Keys: keys, Subscriber: "https://blog.example", HTTPClient: p.srv.Client()})}
}

func (s *sender) Send(ctx context.Context, t notify.Target, payload []byte) (notify.Result, error) {
	s.mu.Lock()
	s.payloads = append(s.payloads, string(payload))
	s.mu.Unlock()
	res, err := s.c.Send(ctx, webpush.Subscription{Endpoint: t.Endpoint, P256dh: t.P256dh, Auth: t.Auth}, payload)
	out := notify.Result{Outcome: notify.Outcome(res.Outcome), RetryAfter: res.RetryAfter}
	if out.Outcome == notify.Delivered {
		s.mu.Lock()
		s.delivered++
		s.mu.Unlock()
	}
	return out, err
}

func (s *sender) deliveredCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.delivered
}

func (s *sender) messages(t *testing.T) []map[string]string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]string
	for _, p := range s.payloads {
		var m map[string]string
		if err := json.Unmarshal([]byte(p), &m); err != nil {
			t.Fatalf("payload %q: %v", p, err)
		}
		out = append(out, m)
	}
	return out
}

type fixture struct {
	env    *testkit.Env
	svc    *notify.Service
	queue  *jobs.Queue
	push   *pushService
	sender *sender
	ctx    context.Context

	started   bool
	delivered int // reported by deliver so far
}

// newFixture returns real services on env whose notify sends to a local push
// service through a fast-polling job queue, started by the first deliver.
func newFixture(t *testing.T, env *testkit.Env) *fixture {
	t.Helper()
	p := newPushService(t)
	f := &fixture{env: env, push: p, sender: newSender(t, p), ctx: context.Background()}
	f.queue, f.svc = deliveryQueue(t, env, notify.Options{
		Now:           env.Clock.Now,
		AllowEndpoint: func(u *url.URL) bool { return strings.HasPrefix(u.String(), p.srv.URL+"/") },
	}, f.sender)
	return f
}

// deliveryQueue returns a notify service whose deliveries run on its own
// fast-polling queue on env's engine with sender, stopped when t ends.
func deliveryQueue(t *testing.T, env *testkit.Env, opts notify.Options, sender notify.Sender) (*jobs.Queue, *notify.Service) {
	t.Helper()
	newQueue := jobs.NewPostgres
	if env.Engine == "sqlite" {
		newQueue = jobs.NewSQLite
	}
	q, err := newQueue(env.DB, jobs.Options{PollInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := q.Stop(ctx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	})
	opts.Jobs = q
	svc := notify.New(env.DB, opts)
	svc.RegisterDelivery(sender)
	return q, svc
}

// pendingDeliveries counts delivery jobs not yet finished.
func pendingDeliveries(t *testing.T, env *testkit.Env) int {
	t.Helper()
	var n int
	if err := env.DB.Read.QueryRowContext(context.Background(), `SELECT count(*) FROM river_job
		WHERE kind = 'push_deliver' AND state NOT IN ('completed', 'cancelled', 'discarded')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func waitDelivered(t *testing.T, env *testkit.Env) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for pendingDeliveries(t, env) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for queued notifications")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// subscription returns browser-generated keys for endpoint.
func subscription(t *testing.T, userID string, key []byte, endpoint string) notify.SubscribeInput {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	enc := base64.RawURLEncoding
	return notify.SubscribeInput{
		UserID: userID, SessionKey: key, Endpoint: endpoint, UserAgent: chromeAndroid,
		P256dh: enc.EncodeToString(k.PublicKey().Bytes()), Auth: enc.EncodeToString(auth),
	}
}

func (f *fixture) subscribe(t *testing.T, userID string, key []byte, path string) notify.Device {
	t.Helper()
	d, err := f.svc.Subscribe(f.ctx, subscription(t, userID, key, f.push.srv.URL+path))
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	return d
}

func (f *fixture) devices(t *testing.T, userID string, key []byte) []notify.Device {
	t.Helper()
	d, err := f.svc.Devices(f.ctx, userID, key)
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	return d
}

// deliver runs every queued notification to its end and returns how many
// were delivered since the last call.
func (f *fixture) deliver(t *testing.T) int {
	t.Helper()
	if !f.started {
		if err := f.queue.Start(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.started = true
	}
	waitDelivered(t, f.env)
	total := f.sender.deliveredCount()
	n := total - f.delivered
	f.delivered = total
	return n
}

func (f *fixture) publish(t *testing.T, ownerID, via string) {
	t.Helper()
	if err := f.postPublished(notify.Post{AuthorID: ownerID, Via: via, Title: "Hello", Excerpt: "World", URL: "/p/abc/hello"}); err != nil {
		t.Fatalf("PostPublishedTx: %v", err)
	}
}

// postPublished runs PostPublishedTx in its own committed transaction, as
// a publish does.
func (f *fixture) postPublished(p notify.Post) error {
	return f.env.DB.Tx(f.ctx, func(tx *store.WriteTx) error { return f.svc.PostPublishedTx(f.ctx, tx, p) })
}

func session(t *testing.T, env *testkit.Env, userID string) []byte {
	t.Helper()
	return identity.SessionKey(env.Session(t, userID))
}

func TestSubscribeListsTheDeviceForItsOwnerOnly(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		member := f.env.Member(t, admin, "member@example.com", "Member")
		here, there := session(t, f.env, admin.ID), session(t, f.env, admin.ID)

		phone := f.subscribe(t, admin.ID, here, "/phone")
		if phone.Label != "Chrome on Android" || !phone.Current || phone.ID == "" {
			t.Fatalf("Subscribe = %+v", phone)
		}
		laptop := f.subscribe(t, admin.ID, there, "/laptop")

		devices, err := f.svc.Devices(f.ctx, admin.ID, here)
		if err != nil {
			t.Fatal(err)
		}
		if len(devices) != 2 || devices[0].ID != phone.ID || !devices[0].Current || devices[1].ID != laptop.ID || devices[1].Current {
			t.Fatalf("Devices = %+v", devices)
		}

		// Another user sees none of them and cannot remove them.
		if got, err := f.svc.Devices(f.ctx, member.ID, session(t, f.env, member.ID)); err != nil || len(got) != 0 {
			t.Fatalf("member Devices = %+v, %v", got, err)
		}
		if err := f.svc.RemoveDevice(f.ctx, member.ID, phone.ID); !errors.Is(err, notify.ErrNotFound) {
			t.Fatalf("member RemoveDevice = %v, want ErrNotFound", err)
		}
		if err := f.svc.RemoveDevice(f.ctx, admin.ID, phone.ID); err != nil {
			t.Fatalf("RemoveDevice: %v", err)
		}
		if got := f.devices(t, admin.ID, here); len(got) != 1 || got[0].ID != laptop.ID {
			t.Fatalf("after remove Devices = %+v", got)
		}
	})
}

func TestEmptyOwnerIsAValidationError(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		var ve *notify.ValidationError
		checks := map[string]error{
			"Devices":         func() error { _, err := f.svc.Devices(f.ctx, "", []byte("k")); return err }(),
			"RemoveDevice":    f.svc.RemoveDevice(f.ctx, "", "x"),
			"Unsubscribe":     f.svc.Unsubscribe(f.ctx, "", "x"),
			"SendTest":        f.svc.SendTest(f.ctx, "", []byte("k")),
			"PostPublishedTx": f.postPublished(notify.Post{Via: "pat:x"}),
			"Subscribe": func() error {
				_, err := f.svc.Subscribe(f.ctx, notify.SubscribeInput{SessionKey: []byte("k")})
				return err
			}(),
		}
		for op, err := range checks {
			if !errors.As(err, &ve) || ve.Field != "user" {
				t.Errorf("%s with empty owner = %v, want user validation error", op, err)
			}
		}
		if err := f.postPublished(notify.Post{AuthorID: "x", Via: "pat:x", TeamVisible: true}); !errors.As(err, &ve) || ve.Field != "team" {
			t.Errorf("PostPublishedTx team-visible with empty team = %v, want team validation error", err)
		}
	})
}

func TestSubscribeValidatesTheSubscription(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		admin := env.Admin(t, "admin@example.com", "Admin")
		key := session(t, env, admin.ID)
		ctx := context.Background()
		for _, tc := range []struct {
			name  string
			edit  func(*notify.SubscribeInput)
			field string
		}{
			{"http endpoint", func(in *notify.SubscribeInput) { in.Endpoint = "http://fcm.googleapis.com/fcm/send/x" }, "endpoint"},
			{"unknown host", func(in *notify.SubscribeInput) { in.Endpoint = "https://169.254.169.254/latest" }, "endpoint"},
			{"lookalike host", func(in *notify.SubscribeInput) { in.Endpoint = "https://evilpush.apple.com.example/x" }, "endpoint"},
			{"explicit port", func(in *notify.SubscribeInput) { in.Endpoint = "https://fcm.googleapis.com:8443/fcm/send/x" }, "endpoint"},
			{"bad p256dh", func(in *notify.SubscribeInput) { in.P256dh = "AAAA" }, "p256dh"},
			{"bad auth", func(in *notify.SubscribeInput) { in.Auth = "not base64!" }, "auth"},
			{"no session", func(in *notify.SubscribeInput) { in.SessionKey = nil }, "session"},
			{"another user's session", func(in *notify.SubscribeInput) {
				in.SessionKey = session(t, env, env.Member(t, admin, "m@example.com", "M").ID)
			}, "session"},
		} {
			in := subscription(t, admin.ID, key, "https://fcm.googleapis.com/fcm/send/abc")
			tc.edit(&in)
			var ve *notify.ValidationError
			if _, err := env.Notify.Subscribe(ctx, in); !errors.As(err, &ve) || ve.Field != tc.field {
				t.Errorf("%s: Subscribe = %v, want %s validation error", tc.name, err, tc.field)
			}
		}
		// The default allowlist admits the browser push services.
		for _, ep := range []string{
			"https://fcm.googleapis.com/fcm/send/abc",
			"https://updates.push.services.mozilla.com/wpush/v2/abc",
			"https://web.push.apple.com/abc",
			"https://wns2-par02p.notify.windows.com/w/?token=abc",
		} {
			if _, err := env.Notify.Subscribe(ctx, subscription(t, admin.ID, key, ep)); err != nil {
				t.Errorf("Subscribe(%s) = %v", ep, err)
			}
		}
	})
}

func TestPublishNotifiesTheOwnersDevicesUnlessPublishedInTheBrowser(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		member := f.env.Member(t, admin, "member@example.com", "Member")
		key := session(t, f.env, admin.ID)
		f.subscribe(t, admin.ID, key, "/admin-phone")
		f.subscribe(t, member.ID, session(t, f.env, member.ID), "/member-phone")

		f.publish(t, admin.ID, notify.ViaWeb)
		if n := f.deliver(t); n != 0 {
			t.Fatalf("web publish delivered %d", n)
		}
		f.publish(t, admin.ID, "pat:laptop")
		if n := f.deliver(t); n != 1 {
			t.Fatalf("agent publish delivered %d, want 1", n)
		}
		if f.push.count("/admin-phone") != 1 || f.push.count("/member-phone") != 0 {
			t.Fatalf("hits admin=%d member=%d", f.push.count("/admin-phone"), f.push.count("/member-phone"))
		}
		msgs := f.sender.messages(t)
		want := map[string]string{"type": "post", "title": "Hello", "body": "World", "url": "/p/abc/hello"}
		if len(msgs) != 1 || msgs[0]["type"] != want["type"] || msgs[0]["title"] != want["title"] || msgs[0]["body"] != want["body"] || msgs[0]["url"] != want["url"] {
			t.Fatalf("messages = %v", msgs)
		}
		devices := f.devices(t, admin.ID, key)
		if !devices[0].LastSuccessAt.Equal(f.env.Clock.Now().UTC().Truncate(time.Microsecond)) {
			t.Errorf("LastSuccessAt = %v", devices[0].LastSuccessAt)
		}
		if n := f.deliver(t); n != 0 {
			t.Errorf("delivered twice: %d", n)
		}
	})
}

// Deliveries are enqueued in the publish transaction: they exist exactly
// when it commits, one per live device of the owner.
func TestPublishEnqueuesDeliveriesInThePublishTransaction(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		member := f.env.Member(t, admin, "member@example.com", "Member")
		f.subscribe(t, admin.ID, session(t, f.env, admin.ID), "/phone")
		f.subscribe(t, admin.ID, session(t, f.env, admin.ID), "/laptop")
		f.subscribe(t, member.ID, session(t, f.env, member.ID), "/member")
		post := notify.Post{AuthorID: admin.ID, Via: "pat:x", Title: "Hello", URL: "/p/abc/hello"}

		abort := errors.New("publish rolled back")
		err := f.env.DB.Tx(f.ctx, func(tx *store.WriteTx) error {
			if err := f.svc.PostPublishedTx(f.ctx, tx, post); err != nil {
				return err
			}
			return abort
		})
		if !errors.Is(err, abort) {
			t.Fatalf("Tx = %v", err)
		}
		if n := pendingDeliveries(t, f.env); n != 0 {
			t.Fatalf("rolled-back publish queued %d deliveries", n)
		}

		post.Via = notify.ViaWeb
		if err := f.postPublished(post); err != nil {
			t.Fatal(err)
		}
		if n := pendingDeliveries(t, f.env); n != 0 {
			t.Fatalf("browser publish queued %d deliveries", n)
		}

		post.Via = "pat:x"
		if err := f.postPublished(post); err != nil {
			t.Fatal(err)
		}
		if n := pendingDeliveries(t, f.env); n != 2 {
			t.Fatalf("committed publish queued %d deliveries, want 2", n)
		}
	})
}

func TestEndedSessionsDisabledOwnersAndExpiredSessionsGetNothing(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")

		// Sign out: the subscription goes with the session.
		token := f.env.Session(t, admin.ID)
		f.subscribe(t, admin.ID, identity.SessionKey(token), "/signed-out")
		if err := f.env.Identity.EndSession(f.ctx, token); err != nil {
			t.Fatal(err)
		}
		if got := f.devices(t, admin.ID, nil); len(got) != 0 {
			t.Fatalf("after sign-out Devices = %+v", got)
		}

		// An expired session that was not cleaned up yet is not live either.
		f.subscribe(t, admin.ID, session(t, f.env, admin.ID), "/stale")
		f.env.Clock.Advance(identity.SessionIdle + time.Minute)
		f.publish(t, admin.ID, "pat:x")
		if n := f.deliver(t); n != 0 || f.push.count("/stale") != 0 {
			t.Fatalf("expired session delivered %d", n)
		}

		// A disabled member gets nothing.
		member := f.env.Member(t, admin, "member@example.com", "Member")
		f.subscribe(t, member.ID, session(t, f.env, member.ID), "/disabled")
		if err := f.env.Identity.SetDisabled(f.ctx, admin.ID, member.ID, true); err != nil {
			t.Fatal(err)
		}
		f.publish(t, member.ID, "pat:x")
		if n := f.deliver(t); n != 0 || f.push.count("/disabled") != 0 {
			t.Fatalf("disabled owner delivered %d", n)
		}
	})
}

func TestEndpointMovesToTheUserWhoSubscribedItLast(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		member := f.env.Member(t, admin, "member@example.com", "Member")
		f.subscribe(t, admin.ID, session(t, f.env, admin.ID), "/shared-browser")
		f.publish(t, admin.ID, "pat:x") // queued for the admin, not yet sent

		f.subscribe(t, member.ID, session(t, f.env, member.ID), "/shared-browser")
		if got := f.devices(t, admin.ID, nil); len(got) != 0 {
			t.Fatalf("admin still has the device: %+v", got)
		}
		if n := f.deliver(t); n != 0 {
			t.Fatalf("admin's queued post reached the member's browser (%d)", n)
		}
	})
}

// deliveryJob is a delivery to device d, queued now.
func (f *fixture) deliveryJob(d notify.Device, retries int) *jobs.Job[notify.DeliveryArgs] {
	return &jobs.Job[notify.DeliveryArgs]{Attempt: 1, Retries: retries, Args: notify.DeliveryArgs{
		SubscriptionID: d.ID, Payload: []byte(`{"type":"post","title":"Hello"}`),
		ExpiresAt: f.env.Clock.Now().Add(notify.JobTTL),
	}}
}

func TestDeliveryOutcomes(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		key := session(t, f.env, admin.ID)
		phone := f.subscribe(t, admin.ID, key, "/phone")
		w := f.svc.DeliveryWorker(f.sender)
		work := func(j *jobs.Job[notify.DeliveryArgs]) error {
			t.Helper()
			return w.Work(f.ctx, j)
		}

		// Rejected: dropped, device kept.
		f.push.answer(nil, http.StatusBadRequest)
		if err := work(f.deliveryJob(phone, 0)); !jobs.IsCancel(err) {
			t.Fatalf("rejected = %v, want cancel", err)
		}
		if got := f.devices(t, admin.ID, key); len(got) != 1 || !got[0].LastSuccessAt.IsZero() {
			t.Fatalf("after rejection devices = %+v", got)
		}

		// Retry: backoff 30s, 1m, 2m, … capped at an hour; never before Retry-After.
		for _, tc := range []struct {
			retries    int
			retryAfter string
			want       time.Duration
		}{
			{0, "", 30 * time.Second},
			{1, "", time.Minute},
			{3, "", 4 * time.Minute},
			{20, "", time.Hour},
			{0, "120", 2 * time.Minute},
			{3, "120", 4 * time.Minute},
		} {
			var h map[string]string
			if tc.retryAfter != "" {
				h = map[string]string{"Retry-After": tc.retryAfter}
			}
			f.push.answer(h, http.StatusServiceUnavailable)
			if d, ok := jobs.RetryDelay(work(f.deliveryJob(phone, tc.retries))); !ok || d != tc.want {
				t.Errorf("retry after %d retries, Retry-After %q = %v, %v; want %v", tc.retries, tc.retryAfter, d, ok, tc.want)
			}
		}

		// A retry that would land after expiry drops the message.
		f.push.answer(nil, http.StatusServiceUnavailable)
		soon := f.deliveryJob(phone, 0)
		soon.Args.ExpiresAt = f.env.Clock.Now().Add(10 * time.Second)
		if err := work(soon); !jobs.IsCancel(err) {
			t.Fatalf("retry past expiry = %v, want cancel", err)
		}
		// An expired message is not sent at all.
		hits := f.push.count("/phone")
		expired := f.deliveryJob(phone, 5)
		f.env.Clock.Advance(notify.JobTTL)
		if err := work(expired); !jobs.IsCancel(err) || f.push.count("/phone") != hits {
			t.Fatalf("expired = %v (hits %d -> %d), want cancel without sending", err, hits, f.push.count("/phone"))
		}

		// Delivered: the device's last success is recorded.
		f.push.answer(nil)
		if err := work(f.deliveryJob(phone, 0)); err != nil {
			t.Fatalf("delivered = %v", err)
		}
		if got := f.devices(t, admin.ID, key); len(got) != 1 || !got[0].LastSuccessAt.Equal(f.env.Clock.Now().UTC().Truncate(time.Microsecond)) {
			t.Fatalf("after delivery devices = %+v", got)
		}

		// Gone: the device is forgotten; later deliveries to it send nothing.
		f.push.answer(nil, http.StatusGone)
		if err := work(f.deliveryJob(phone, 0)); err != nil {
			t.Fatalf("gone = %v", err)
		}
		if got := f.devices(t, admin.ID, key); len(got) != 0 {
			t.Fatalf("gone device kept: %+v", got)
		}
		hits = f.push.count("/phone")
		if err := work(f.deliveryJob(phone, 0)); err != nil || f.push.count("/phone") != hits {
			t.Fatalf("delivery to a forgotten device = %v (hits %d -> %d), want nothing sent", err, hits, f.push.count("/phone"))
		}
	})
}

// cancelingSender stops the worker mid-send, as a shutdown would.
type cancelingSender struct{ cancel context.CancelFunc }

func (c cancelingSender) Send(context.Context, notify.Target, []byte) (notify.Result, error) {
	c.cancel()
	return notify.Result{Outcome: notify.Retry}, context.Canceled
}

// A message cut short by shutdown goes back to the queue at once.
func TestShutdownReturnsUnsentJobsToTheQueue(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		phone := f.subscribe(t, admin.ID, session(t, f.env, admin.ID), "/phone")
		ctx, cancel := context.WithCancel(f.ctx)
		err := f.svc.DeliveryWorker(cancelingSender{cancel}).Work(ctx, f.deliveryJob(phone, 0))
		if d, ok := jobs.RetryDelay(err); !ok || d != 0 {
			t.Fatalf("Work during shutdown = %v, want an immediate retry", err)
		}
	})
}

// Queues sharing a database deliver concurrently; each notification is sent
// once.
func TestConcurrentWorkersSendEachNotificationOnce(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		f.subscribe(t, admin.ID, session(t, f.env, admin.ID), "/phone")
		const posts = 40
		for range posts {
			f.publish(t, admin.ID, "pat:x")
		}
		opts := notify.Options{Now: f.env.Clock.Now, AllowEndpoint: func(*url.URL) bool { return true }}
		for range 2 {
			q, _ := deliveryQueue(t, f.env, opts, f.sender)
			if err := q.Start(f.ctx); err != nil {
				t.Fatal(err)
			}
		}
		if n := f.deliver(t); n != posts || f.push.count("/phone") != posts {
			t.Fatalf("delivered %d, push service hit %d times; want %d each", n, f.push.count("/phone"), posts)
		}
	})
}

func TestSendTestReachesOnlyThisSessionsDevice(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		here, there := session(t, f.env, admin.ID), session(t, f.env, admin.ID)
		if err := f.svc.SendTest(f.ctx, admin.ID, here); !errors.Is(err, notify.ErrNotFound) {
			t.Fatalf("SendTest without device = %v, want ErrNotFound", err)
		}
		f.subscribe(t, admin.ID, here, "/here")
		f.subscribe(t, admin.ID, there, "/there")
		if err := f.svc.SendTest(f.ctx, admin.ID, here); err != nil {
			t.Fatal(err)
		}
		f.deliver(t)
		if f.push.count("/here") != 1 || f.push.count("/there") != 0 {
			t.Fatalf("hits here=%d there=%d", f.push.count("/here"), f.push.count("/there"))
		}
		if msgs := f.sender.messages(t); len(msgs) != 1 || msgs[0]["type"] != "test" {
			t.Fatalf("messages = %v", msgs)
		}
	})
}

func TestUnsubscribeTurnsTheBrowserOff(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		admin := f.env.Admin(t, "admin@example.com", "Admin")
		member := f.env.Member(t, admin, "member@example.com", "Member")
		key := session(t, f.env, admin.ID)
		f.subscribe(t, admin.ID, key, "/phone")
		endpoint := f.push.srv.URL + "/phone"
		if err := f.svc.Unsubscribe(f.ctx, member.ID, endpoint); err != nil {
			t.Fatal(err)
		}
		if got := f.devices(t, admin.ID, key); len(got) != 1 {
			t.Fatalf("another user's Unsubscribe removed the device")
		}
		if err := f.svc.Unsubscribe(f.ctx, admin.ID, endpoint); err != nil {
			t.Fatal(err)
		}
		if got := f.devices(t, admin.ID, key); len(got) != 0 {
			t.Fatalf("Devices after Unsubscribe = %+v", got)
		}
	})
}

func TestEnsureKeysCreatesOnceAndKeepsThem(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		f := newFixture(t, env)
		calls := 0
		gen := func() (notify.Keys, error) {
			calls++
			k, err := webpush.GenerateKeys()
			return notify.Keys{Public: k.Public, Private: k.Private}, err
		}
		a, err := f.svc.EnsureKeys(f.ctx, gen)
		if err != nil || a.Public == "" || a.Private == "" {
			t.Fatalf("EnsureKeys = %+v, %v", a, err)
		}
		b, err := f.svc.EnsureKeys(f.ctx, gen)
		if err != nil || b != a || calls != 1 {
			t.Fatalf("second EnsureKeys = %+v, %v (generated %d times)", b, err, calls)
		}
	})
}
