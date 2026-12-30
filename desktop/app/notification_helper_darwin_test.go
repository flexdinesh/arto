package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/desktopnotify"
)

func TestNotificationHelperRejectsUnpackedBinary(t *testing.T) {
	t.Parallel()
	app, err := installationFor("arto-dev")
	if err != nil {
		t.Fatal(err)
	}
	if err := runNotificationHelper(app, []string{"permission"}); err == nil ||
		!strings.Contains(err.Error(), "requires the installed Arto desktop") {
		t.Fatalf("runNotificationHelper() error = %v", err)
	}
}

func TestReadNotificationNotice(t *testing.T) {
	t.Parallel()
	notice := desktopnotify.Notice{ArtifactID: "abc234", Title: "Published 日本語"}
	encoded, err := json.Marshal(notice)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := readNotificationNotice(strings.NewReader(string(encoded))); err != nil || got != notice {
		t.Fatalf("readNotificationNotice() = %+v, %v", got, err)
	}
	for _, raw := range []string{
		`null`,
		`{"ArtifactID":"abc234","Title":" "}`,
		`{"ArtifactID":"../../path","Title":"Release"}`,
		string(encoded) + ` {}`,
		string(encoded) + strings.Repeat(" ", 4096),
	} {
		if _, err := readNotificationNotice(strings.NewReader(raw)); err == nil {
			t.Fatalf("accepted invalid notification payload of %d bytes", len(raw))
		}
	}
}

func TestNotificationAuthorizationStatus(t *testing.T) {
	t.Parallel()
	for status, want := range []desktopnotify.Permission{
		desktopnotify.Prompt,
		desktopnotify.Denied,
		desktopnotify.Authorized,
		desktopnotify.Authorized,
		desktopnotify.Authorized,
		desktopnotify.Unavailable,
	} {
		if got := notificationAuthorizationStatus(status); got != want {
			t.Errorf("notificationAuthorizationStatus(%d) = %q, want %q", status, got, want)
		}
	}
}
