package desktopnotify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDarwinNotificationHelperProtocol(t *testing.T) {
	t.Parallel()
	exe := filepath.Join(t.TempDir(), "Arto Dev.app", "Contents", "MacOS", "arto-dev-desktop")
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
[ "$#" = 2 ] && [ "$1" = --notification-helper ] || exit 1
case "$2" in
  permission) printf 'prompt\n' ;;
  request) printf 'authorized\n' ;;
  show) cat > "$0.json" ;;
  clear) touch "$0.cleared" ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	backend := NewPlatform(Installation{Executable: exe})
	defer backend.Close()
	if p, err := backend.Permission(t.Context()); err != nil || p != Prompt {
		t.Fatalf("Permission() = %q, %v", p, err)
	}
	if p, err := backend.Request(t.Context()); err != nil || p != Authorized {
		t.Fatalf("Request() = %q, %v", p, err)
	}
	if err := backend.Show(t.Context(), Notice{ArtifactID: "../artifact", Title: "Invalid"}); err == nil {
		t.Fatal("Show() accepted an invalid artifact ID")
	}
	if _, err := os.Stat(exe + ".json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Show() reached the helper with an invalid artifact ID: %v", err)
	}
	notice := Notice{ArtifactID: "abc234", Title: "Release notes\n$HOME and \"quotes\""}
	if err := backend.Show(t.Context(), notice); err != nil {
		t.Fatal(err)
	}
	input, err := os.ReadFile(exe + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var got Notice
	if err := json.Unmarshal(input, &got); err != nil || got != notice {
		t.Fatalf("helper stdin = %q, decoded notice = %+v, err = %v", input, got, err)
	}
	if err := backend.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(exe + ".cleared"); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinNotificationHelperUnavailable(t *testing.T) {
	t.Parallel()
	backend := NewPlatform(Installation{Executable: filepath.Join(t.TempDir(), "missing")})
	if p, err := backend.Permission(t.Context()); err != nil || p != Unavailable {
		t.Fatalf("Permission() = %q, %v", p, err)
	}
}

func TestDarwinNotificationHelperDeadline(t *testing.T) {
	t.Parallel()
	exe := filepath.Join(t.TempDir(), "helper")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	backend := NewPlatform(Installation{Executable: exe})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := backend.Request(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Request() error = %v, want context deadline exceeded", err)
	}
}
