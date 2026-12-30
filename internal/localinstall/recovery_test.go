package localinstall

import (
	"os"
	"path/filepath"
	"testing"
)

func TestActivationRecoveryBothSidesOfSwap(t *testing.T) {
	t.Parallel()
	for _, switched := range []bool{false, true} {
		name := "before swap"
		if switched {
			name = "after swap"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l, s := journalFixture(t)
			if switched {
				if err := placeApp(l, s.Current, s.Pending, s.Pending.Next); err != nil {
					t.Fatal(err)
				}
			}
			disk, err := readState(l.root)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := placeApp(l, disk.Current, disk.Pending, disk.Current); err != nil {
					t.Fatal(err)
				}
			}
			stage := stagePath(l, disk.Pending)
			if err := finish(l, &disk, disk.Current); err != nil {
				t.Fatal(err)
			}
			assertRecovered(t, l, stage, s.Current)
		})
	}
}

func TestCommitRecoveryAfterCleaningStage(t *testing.T) {
	t.Parallel()
	l, s := journalFixture(t)
	next := s.Pending.Next
	stage := stagePath(l, s.Pending)
	if err := placeApp(l, s.Current, s.Pending, next); err != nil {
		t.Fatal(err)
	}
	s.Pending.Keep = true
	if err := s.save(l.root); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(stage); err != nil {
		t.Fatal(err)
	}
	disk, err := readState(l.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(l, &disk, disk.Pending.Next); err != nil {
		t.Fatal(err)
	}
	assertRecovered(t, l, stage, next)
}

func TestInterruptedUninstallPreservesUnrelatedFiles(t *testing.T) {
	t.Parallel()
	l, s := journalFixture(t)
	s.Pending.Next = nil
	stage := stagePath(l, s.Pending)
	if err := os.RemoveAll(stagedApp(l, stage)); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(l.root, "keep")
	if err := os.WriteFile(foreign, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(l.root); err != nil {
		t.Fatal(err)
	}
	if err := placeApp(l, s.Current, s.Pending, nil); err != nil {
		t.Fatal(err)
	}
	disk, err := readState(l.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := placeApp(l, disk.Current, disk.Pending, nil); err != nil {
		t.Fatal(err)
	}
	if err := finish(l, &disk, nil); err != nil {
		t.Fatal(err)
	}
	assertRecovered(t, l, stage, nil)
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "keep" {
		t.Fatalf("unrelated file changed: %q, %v", data, err)
	}
}

func TestActivationRecoveryRefusesEditedApp(t *testing.T) {
	t.Parallel()
	l, s := journalFixture(t)
	path := filepath.Join(l.app, "arto")
	if err := os.WriteFile(path, []byte("foreign"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := placeApp(l, s.Current, s.Pending, s.Pending.Next); err == nil {
		t.Fatal("recovery adopted or replaced an edited application")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "foreign" {
		t.Fatalf("foreign contents changed: %q, %v", data, err)
	}
}

func journalFixture(t *testing.T) (layout, state) {
	t.Helper()
	l := installLayout(t.TempDir(), "arto", false)
	if err := os.MkdirAll(l.root, 0o700); err != nil {
		t.Fatal(err)
	}
	stage, err := os.MkdirTemp(l.root, ".arto-activation-")
	if err != nil {
		t.Fatal(err)
	}
	s := state{
		Current: testPayload(t, l.app, "old payload"),
		Pending: &transaction{Stage: filepath.Base(stage), Next: testPayload(t, stagedApp(l, stage), "next payload")},
	}
	if err := s.save(l.root); err != nil {
		t.Fatal(err)
	}
	return l, s
}

func testPayload(t *testing.T, dir, text string) *record {
	t.Helper()
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "arto"), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	digest, err := appDigest(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	return &record{AppDigest: digest}
}

func assertRecovered(t *testing.T, l layout, stage string, want *record) {
	t.Helper()
	if err := checkApp(l.app, want); err != nil {
		t.Fatal(err)
	}
	disk, err := readState(l.root)
	if err != nil || disk.Pending != nil || recordDigest(disk.Current) != recordDigest(want) {
		t.Fatalf("unexpected state after recovery: %+v, %v", disk, err)
	}
	if _, err := os.Lstat(stage); !os.IsNotExist(err) {
		t.Fatalf("unexpected stage after recovery: %v", err)
	}
}
