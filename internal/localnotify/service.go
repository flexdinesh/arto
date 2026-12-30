// Package localnotify is the local installation's desktop notification
// settings: the owner turns notices on, asking the desktop for permission
// when needed. notify owns the preference and shows the notices (ADR 0030);
// this package adapts the desktop backend to it.
package localnotify

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/flexdinesh/arto/internal/desktopnotify"
	"github.com/flexdinesh/arto/internal/notify"
)

const (
	nativeTimeout  = 3 * time.Second
	requestTimeout = 2 * time.Minute
)

// Service runs the settings' permission requests. It is safe for concurrent
// use.
type Service struct {
	native  *notify.Native
	backend desktopnotify.Backend
	logger  *slog.Logger
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu      sync.Mutex
	request *permissionRequest
}

type permissionRequest struct{ cancel context.CancelFunc }

type Settings struct {
	Enabled    bool
	Requesting bool
	Permission desktopnotify.Permission
}

// New returns the settings over native's preference and backend. A
// permission request ends when ctx ends or at Close.
func New(ctx context.Context, native *notify.Native, backend desktopnotify.Backend, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(ctx)
	return &Service{native: native, backend: backend, logger: logger, ctx: ctx, cancel: cancel}
}

// Close ends a pending permission request and waits for it. The caller
// closes the backend.
func (s *Service) Close() {
	s.cancel()
	s.wg.Wait()
}

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	enabled, err := s.native.Enabled(ctx)
	if err != nil {
		return Settings{}, err
	}
	if s.request != nil {
		return Settings{Enabled: enabled, Requesting: true}, nil
	}
	permission := s.permission(ctx)
	if enabled && revoked(permission) {
		if err := s.native.SetEnabled(ctx, false); err != nil {
			return Settings{}, err
		}
		enabled = false
	}
	return Settings{Enabled: enabled, Permission: permission}, nil
}

func (s *Service) SetEnabled(ctx context.Context, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !enabled {
		if s.request != nil {
			s.request.cancel()
			s.request = nil
		}
		return s.native.SetEnabled(ctx, false)
	}
	if s.request != nil || s.ctx.Err() != nil {
		return nil
	}
	permission := s.permission(ctx)
	if permitsDelivery(permission) {
		return s.native.SetEnabled(ctx, true)
	}
	if revoked(permission) {
		s.requestPermission()
	}
	return nil
}

func (s *Service) requestPermission() {
	ctx, cancel := context.WithTimeout(s.ctx, requestTimeout)
	request := &permissionRequest{cancel: cancel}
	s.request = request
	s.wg.Go(func() {
		defer cancel()
		permission, err := s.backend.Request(ctx)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.request != request {
			return
		}
		s.request = nil
		if err == nil && permitsDelivery(permission) && ctx.Err() == nil {
			err = s.native.SetEnabled(ctx, true)
		}
		if err != nil && s.ctx.Err() == nil {
			s.logger.Warn("request native notification permission", "err", err)
		}
	})
}

func (s *Service) permission(ctx context.Context) desktopnotify.Permission {
	ctx, cancel := context.WithTimeout(ctx, nativeTimeout)
	defer cancel()
	permission, err := s.backend.Permission(ctx)
	if err != nil {
		s.logger.Warn("check native notification permission", "err", err)
		return desktopnotify.Unavailable
	}
	return permission
}

func permitsDelivery(permission desktopnotify.Permission) bool {
	return permission == desktopnotify.Authorized || permission == desktopnotify.ManagedByDesktop
}

func revoked(permission desktopnotify.Permission) bool {
	return permission == desktopnotify.Denied || permission == desktopnotify.Prompt
}

// Desktop adapts backend to notify's desktop notices.
func Desktop(backend desktopnotify.Backend) notify.Desktop { return desktop{backend} }

type desktop struct{ b desktopnotify.Backend }

func (d desktop) Permission(ctx context.Context) (notify.DesktopPermission, error) {
	p, err := d.b.Permission(ctx)
	switch {
	case err != nil:
		return notify.DesktopUnavailable, err
	case permitsDelivery(p):
		return notify.DesktopAllowed, nil
	case revoked(p):
		return notify.DesktopRevoked, nil
	default:
		return notify.DesktopUnavailable, nil
	}
}

func (d desktop) Show(ctx context.Context, n notify.DesktopNotice) error {
	return d.b.Show(ctx, desktopnotify.Notice{ArtifactID: n.PostID, Title: n.Title})
}

func (d desktop) Clear(ctx context.Context) error { return d.b.Clear(ctx) }
