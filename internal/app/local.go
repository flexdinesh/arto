package app

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/flexdinesh/arto/internal/account"
	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/backends"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/desktopnotify"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/localnotify"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/telemetry"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/flexdinesh/arto/internal/web"
)

// LocalAgentPath is reserved for the local agent transport. Its routes are
// relative to this prefix and registered separately from the web UI.
const (
	LocalAgentPath   = "/_/agent"
	LocalAgentHost   = "agent.arto.local"
	LocalAgentOrigin = "http://" + LocalAgentHost
)

type LocalOptions struct {
	// Version is the build's version, reported as service.version in
	// telemetry.
	Version             string
	Site                ui.Site
	LinkScheme          string
	Logger              *slog.Logger
	RegisterAgent       func(*http.ServeMux, *agentops.Service)
	NativeNotifications desktopnotify.Backend
}

// OpenLocal composes the local product from cfg (the data directory's
// config.toml) under the private service's data lock. Only the
// owner-checked Unix listener may serve the returned handler. Telemetry
// ([telemetry]) is set up first. The returned cleanup ends a pending
// notification permission request, closes the backends (stopping jobs
// first), closes the desktop backend, then flushes and stops telemetry.
func OpenLocal(ctx context.Context, cfg config.Config, opts LocalOptions) (http.Handler, func(), error) {
	if opts.LinkScheme == "" {
		opts.LinkScheme = "arto"
	}
	if opts.LinkScheme != "arto" && opts.LinkScheme != "arto-dev" {
		return nil, nil, fmt.Errorf("unsupported local link scheme %q", opts.LinkScheme)
	}
	if err := CheckLocal(cfg); err != nil {
		return nil, nil, err
	}
	tel, err := telemetry.Setup(ctx, cfg.Telemetry, opts.Version, opts.Logger)
	if err != nil {
		return nil, nil, err
	}
	b, err := backends.Open(ctx, cfg.Storage, opts.Logger)
	if err != nil {
		_ = tel.Shutdown(context.Background())
		return nil, nil, fmt.Errorf("open local store: %w", err)
	}
	var native *localNative
	if opts.NativeNotifications != nil {
		notices := notify.NewNative(b.DB, notify.NativeOptions{
			Jobs: b.Jobs, Desktop: localnotify.Desktop(opts.NativeNotifications), Logger: opts.Logger,
		})
		native = &localNative{notices: notices, settings: localnotify.New(ctx, notices, opts.NativeNotifications, opts.Logger)}
	}
	cleanup := func() {
		if native != nil {
			native.settings.Close()
		}
		if err := b.Close(context.Background()); err != nil && opts.Logger != nil {
			opts.Logger.Warn("close local storage", "err", err)
		}
		if opts.NativeNotifications != nil {
			opts.NativeNotifications.Close()
		}
		if err := tel.Shutdown(context.Background()); err != nil && opts.Logger != nil {
			opts.Logger.Warn("stop telemetry", "err", err)
		}
	}
	handler, err := composeLocal(ctx, b, native, opts)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return handler, cleanup, nil
}

// localNative is the local desktop notices: their delivery and settings.
type localNative struct {
	notices  *notify.Native
	settings *localnotify.Service
}

// composeLocal bootstraps the owner on open backends, builds the local
// handler and starts the job queue (desktop notices among its workers).
func composeLocal(ctx context.Context, b *backends.Backends, native *localNative, opts LocalOptions) (http.Handler, error) {
	postOpts := posts.Options{Blobs: b.Blobs, Jobs: b.Jobs}
	var settings *localnotify.Service
	if native != nil {
		native.notices.RegisterWorker()
		postOpts.Events = publishEvents(native.notices.PostPublishedTx)
		settings = native.settings
	}
	postSvc := posts.NewService(b.DB, b.Search, postOpts)
	postSvc.RegisterFileCleanup()
	postSvc.RegisterUploadCleanup()
	owner, err := bootstrapLocal(ctx, b.DB, postSvc)
	if err != nil {
		return nil, err
	}
	if _, err := postSvc.RerenderStale(ctx); err != nil {
		return nil, fmt.Errorf("rerender stale local posts: %w", err)
	}

	mediaSvc := newMedia(b)
	mediaSvc.RegisterCleanup()
	mux := http.NewServeMux()
	ui.Register(mux)
	web.RegisterLocal(mux, web.Options{
		Posts: postSvc, Media: mediaSvc, Site: opts.Site, Logger: opts.Logger,
	}, opts.LinkScheme)
	account.RegisterLocal(mux, account.Options{Posts: postSvc, Site: opts.Site, Logger: opts.Logger, CLI: opts.LinkScheme}, settings)
	media.NewHTTP(mediaSvc, opts.Logger).RegisterLocal(mux, media.Owner{TeamID: owner.TeamID, UserID: owner.ID})
	agent := http.NewServeMux()
	if opts.RegisterAgent != nil {
		opts.RegisterAgent(agent, agentops.New(agentops.Options{
			Posts: postSvc, Media: mediaSvc, Links: agentops.LocalLinks(opts.LinkScheme),
			SiteDescription: opts.Site.Description, Local: true, Logger: opts.Logger,
		}))
	}
	agentHandler := http.StripPrefix(LocalAgentPath, agent)
	if err := b.Start(ctx); err != nil {
		return nil, fmt.Errorf("start local jobs: %w", err)
	}

	user := identity.User{ID: owner.ID, DisplayName: owner.DisplayName}
	team := identity.Membership{Team: identity.Team{ID: owner.TeamID}, Role: identity.TeamAdmin}
	routed := telemetry.Route(mux)
	return telemetry.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(authn.WithLocalOwner(r.Context(), user, team))
		if strings.HasPrefix(r.URL.Path, LocalAgentPath+"/") {
			// The desktop bridge forwards webview traffic to the UI origin.
			// Browser-generated requests must never reach the agent adapter.
			if r.Host != LocalAgentHost || len(r.Header.Values("Origin")) != 0 ||
				len(r.Header.Values("Sec-Fetch-Mode")) != 0 {
				http.NotFound(w, r)
				return
			}
			agentHandler.ServeHTTP(w, r)
			return
		}
		routed.ServeHTTP(w, r)
	})), nil
}

// CheckLocal reports whether the local service can run cfg, without
// opening anything.
func CheckLocal(cfg config.Config) error {
	if cfg.Mode != config.ModeLocal {
		return fmt.Errorf("mode = %q in %s conflicts with the local Arto service; set mode = \"local\"", cfg.Mode, cfg.Path)
	}
	if cfg.Teams.Enabled {
		return fmt.Errorf("config %s: %w", cfg.Path, config.ErrLocalTeams)
	}
	return checkShared(cfg)
}

//go:embed welcome.md
var welcomeBody string

func bootstrapLocal(ctx context.Context, db *store.DB, svc *posts.Service) (store.LocalOwner, error) {
	return db.BootstrapLocal(ctx, func(tx *store.WriteTx, owner store.LocalOwner) error {
		persona, err := svc.EnsureDefaultPersonaTx(ctx, tx, owner.ID, "Personal")
		if err != nil {
			return err
		}
		_, err = svc.CreateTx(ctx, tx, posts.CreateInput{
			Actor: posts.Actor{UserID: owner.ID, TeamID: owner.TeamID}, Persona: persona.Handle,
			Title: "Welcome to Arto", BodyMarkdown: welcomeBody,
			Status: posts.StatusPublished, Format: posts.FormatPage, Via: "local-bootstrap",
		})
		return err
	})
}
