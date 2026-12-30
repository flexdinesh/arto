package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/testkit"
)

// logLevels runs New on cfg and returns each logged message's level, and the
// app (closed by t).
func logLevels(t *testing.T, cfg config.Config) (map[string]string, *App, string) {
	t.Helper()
	var logs lockedBuffer
	a, err := New(context.Background(), cfg, "test", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { a.Close() })
	return parseLevels(t, logs.String()), a, logs.String()
}

func parseLevels(t *testing.T, logs string) map[string]string {
	t.Helper()
	levels := map[string]string{}
	for line := range strings.Lines(logs) {
		var rec struct{ Level, Msg string }
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		levels[rec.Msg] = rec.Level
	}
	return levels
}

func wantLevels(t *testing.T, levels map[string]string, want map[string]string, logs string) {
	t.Helper()
	for msg, level := range want {
		if levels[msg] != level {
			t.Errorf("%q logged at %q, want %q\n%s", msg, levels[msg], level, logs)
		}
	}
}

// Startup without accounts logs the one-time setup URL, and logs each signup
// setting stored in the database, warning about those that are on. Without
// Google and with password signup off it warns that nobody new can sign up.
func TestStartupLogsSetupAndSignupSettings(t *testing.T) {
	t.Parallel()
	const nobody = "Google sign-in not configured and password signup is off; invited people cannot create accounts"
	cfg := deployedConfigOn(t, "127.0.0.1:0", sqliteData(t), "http://localhost", "t")
	levels, a, logs := logLevels(t, cfg)
	wantLevels(t, levels, map[string]string{
		setupMsg: "WARN",
		"password signup is on; change it in Admin > Settings": "WARN",
	}, logs)
	if _, ok := levels[nobody]; ok {
		t.Errorf("warned nobody can sign up with password signup on:\n%s", logs)
	}

	kit := testkit.NewDeployedSQLite(t, testkit.Options{Backends: a.backends})
	kit.Settings(t, kit.Admin(t, "ada@example.com", "Ada"), identity.Settings{})
	levels, _, logs = logLevels(t, cfg)
	if strings.Contains(logs, "/setup") || strings.Contains(logs, "no accounts yet") {
		t.Errorf("startup with an account logs setup:\n%s", logs)
	}
	wantLevels(t, levels, map[string]string{
		"password signup is off; change it in Admin > Settings": "INFO",
		nobody: "WARN",
	}, logs)
}

const (
	setupMsg      = "no accounts yet; open this URL to create the first admin"
	setupOtherMsg = "no accounts yet; another server just logged the setup link"
)

// setupLine returns the setup line of a JSON log: its message, url and
// expiry.
func setupLine(t *testing.T, logs string) (msg, link string, expires time.Time) {
	t.Helper()
	for line := range strings.Lines(logs) {
		var rec struct {
			Msg, URL string
			Expires  time.Time
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if strings.HasPrefix(rec.Msg, "no accounts yet;") {
			return rec.Msg, rec.URL, rec.Expires
		}
	}
	t.Fatalf("no setup line in the log:\n%s", logs)
	return "", "", time.Time{}
}

// The first boot without accounts logs a working setup URL under the base
// URL. A second server booting moments later (replicas starting together)
// reuses that link and logs only that another server has it, so the link in
// the first log keeps working.
func TestStartupLogsSetupLinkOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := deployedConfigOn(t, "127.0.0.1:0", sqliteData(t), "https://arto.example", "t")
	before := time.Now()
	_, a, logs := logLevels(t, cfg)
	msg, link, expires := setupLine(t, logs)
	if msg != setupMsg || !strings.HasPrefix(link, "https://arto.example/setup?token=") {
		t.Fatalf("first boot setup line = %q %q\n%s", msg, link, logs)
	}
	if want := before.Add(identity.SetupTokenTTL); expires.Before(want.Add(-time.Minute)) || expires.After(want.Add(time.Minute)) {
		t.Errorf("setup link expires %v, want about %v", expires, want)
	}
	token := strings.TrimPrefix(link, "https://arto.example/setup?token=")
	ids := identity.NewService(a.backends.DB, identity.Options{HashParams: testkit.CheapHash})
	if ok, err := ids.SetupTokenValid(ctx, token); err != nil || !ok {
		t.Fatalf("logged token valid = %v, %v", ok, err)
	}

	_, _, logs = logLevels(t, cfg)
	msg, link, _ = setupLine(t, logs)
	if msg != setupOtherMsg || link != "" || strings.Contains(logs, "token=") {
		t.Errorf("second boot setup line = %q %q, want %q without a url\n%s", msg, link, setupOtherMsg, logs)
	}
	if ok, err := ids.SetupTokenValid(ctx, token); err != nil || !ok {
		t.Errorf("first boot's token after a second boot: valid = %v, %v", ok, err)
	}
}

// A settings change made in Admin is logged when the refresher sees
// it, with the warning when nobody new can sign up.
func TestSettingsChangedLogs(t *testing.T) {
	t.Parallel()
	var logs lockedBuffer
	a, err := New(context.Background(), deployedConfigOn(t, "127.0.0.1:0", sqliteData(t), "http://localhost", "t"), "test", slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { a.Close() })
	a.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	a.settingsChanged(identity.Settings{})
	wantLevels(t, parseLevels(t, logs.String()), map[string]string{
		"signup settings changed in Admin":                                                                "INFO",
		"password signup is off; change it in Admin > Settings":                                           "INFO",
		"Google sign-in not configured and password signup is off; invited people cannot create accounts": "WARN",
	}, logs.String())
}

// The refresher a second Service runs picks up a change another Service
// (another server, through Admin) made, reports it once, and stops when its context ends.
func TestSettingsRefreshPicksUpChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	kit := testkit.NewDeployedSQLite(t, testkit.Options{})
	admin := kit.Admin(t, "ada@example.com", "Ada")
	web := identity.NewService(kit.DB, identity.Options{HashParams: testkit.CheapHash})
	if v, err := web.Settings(ctx); err != nil || v != identity.DefaultSettings {
		t.Fatalf("Settings = %+v, %v; want the defaults", v, err)
	}

	changes := make(chan identity.Settings, 16)
	errs := make(chan error, 16)
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		web.RunSettingsRefresh(runCtx, 5*time.Millisecond,
			func(v identity.Settings) { changes <- v },
			func(err error) { errs <- err })
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})

	want := identity.Settings{PasswordSignup: false}
	kit.Settings(t, admin, want)
	select {
	case v := <-changes:
		if v != want {
			t.Errorf("onChange(%+v), want %+v", v, want)
		}
	case err := <-errs:
		t.Fatalf("refresh: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("refresher did not report the change")
	}
	if got := web.CurrentSettings(); got != want {
		t.Errorf("CurrentSettings = %+v, want %+v", got, want)
	}
	// Unchanged settings are not reported again.
	time.Sleep(50 * time.Millisecond)
	select {
	case v := <-changes:
		t.Errorf("onChange(%+v) without a change", v)
	default:
	}

	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("refresher did not stop when its context ended")
	}
	select {
	case err := <-errs:
		t.Errorf("refresh error: %v", err)
	default:
	}
}
