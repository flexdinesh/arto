package desktopnotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	notificationHelperTimeout = 5 * time.Second
	notificationPromptTimeout = 2 * time.Minute
)

type darwinBackend struct {
	executable string
}

func NewPlatform(install Installation) Backend {
	return darwinBackend{executable: install.Executable}
}

func (b darwinBackend) Permission(ctx context.Context) (Permission, error) {
	return b.permission(ctx, "permission", notificationHelperTimeout)
}

func (b darwinBackend) Request(ctx context.Context) (Permission, error) {
	return b.permission(ctx, "request", notificationPromptTimeout)
}

func (b darwinBackend) permission(ctx context.Context, operation string, timeout time.Duration) (Permission, error) {
	out, err := b.run(ctx, timeout, operation, nil)
	if errors.Is(err, os.ErrNotExist) {
		return Unavailable, nil
	}
	if err != nil {
		return Unavailable, err
	}
	switch p := Permission(strings.TrimSpace(string(out))); p {
	case Unavailable, Denied, Prompt, Authorized:
		return p, nil
	default:
		return Unavailable, errors.New("invalid notification helper permission response")
	}
}

func (b darwinBackend) Show(ctx context.Context, notice Notice) error {
	if !validArtifactID(notice.ArtifactID) {
		return errors.New("invalid notification artifact ID")
	}
	input, err := json.Marshal(notice)
	if err != nil {
		return err
	}
	_, err = b.run(ctx, notificationHelperTimeout, "show", input)
	return err
}

func (b darwinBackend) Clear(ctx context.Context) error {
	_, err := b.run(ctx, notificationHelperTimeout, "clear", nil)
	return err
}

func (b darwinBackend) Close() {}

func (b darwinBackend) run(ctx context.Context, timeout time.Duration, operation string, input []byte) ([]byte, error) {
	if b.executable == "" {
		return nil, os.ErrNotExist
	}
	if !filepath.IsAbs(b.executable) {
		return nil, errors.New("notification helper path must be absolute")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.executable, "--notification-helper", operation)
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("notification helper %s: %w", operation, ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return nil, fmt.Errorf("notification helper %s: %w: %.512s", operation, err, bytes.TrimSpace(exit.Stderr))
	}
	return nil, fmt.Errorf("notification helper %s: %w", operation, err)
}
