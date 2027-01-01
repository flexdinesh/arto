// Package app composes arto: it opens the store, builds the domain services,
// mounts every HTTP adapter on one mux and owns the server lifecycle.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/flexdinesh/arto/internal/account"
	"github.com/flexdinesh/arto/internal/admin"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/backends"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/google"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/oauthserver"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/server"
	"github.com/flexdinesh/arto/internal/telemetry"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/flexdinesh/arto/internal/web"
)

// settingsRefresh is how often the instance settings snapshot is re-read, so
// a change an admin makes (on this or another server) shows on its pages
// within it.
// Signups enforce the stored settings whatever the snapshot says.
const settingsRefresh = 15 * time.Second

// App is a composed arto instance. The caller owns it and must call Close
// (Run does so on return).
type App struct {
	cfg       config.Config
	telemetry *telemetry.Telemetry
	backends  *backends.Backends
	handler   http.Handler
	server    *server.Server
	ids       *identity.Service
	logger    *slog.Logger
}

// CheckDeployed reports whether the deployed web app can run cfg, without
// opening anything.
func CheckDeployed(cfg config.Config) error {
	if cfg.Mode != config.ModeDeployed {
		return fmt.Errorf("mode = %q requires the local Arto service (arto service run); arto -config serves mode = \"deployed\"", cfg.Mode)
	}
	return checkShared(cfg)
}

// Both modes require the embedded frontend.
func checkShared(cfg config.Config) error {
	if _, err := ui.ReactEntry(); err != nil {
		return err
	}
	return backends.Check(cfg.Storage)
}

// New sets up telemetry ([telemetry], so the backends' startup is traced),
// opens the storage backends, claims or verifies deployed mode before
// anything else writes, re-renders posts produced by an older renderer and
// builds the HTTP handler. It does not start listening.
func New(ctx context.Context, cfg config.Config, version string, logger *slog.Logger) (*App, error) {
	if err := CheckDeployed(cfg); err != nil {
		return nil, err
	}
	tel, err := telemetry.Setup(ctx, cfg.Telemetry, version, logger)
	if err != nil {
		return nil, err
	}
	b, err := backends.Open(ctx, cfg.Storage, logger)
	if err != nil {
		_ = tel.Shutdown(context.Background())
		return nil, fmt.Errorf("open store: %w", err)
	}
	a, err := newDeployed(ctx, cfg, b, version, logger)
	if err != nil {
		_ = b.Close(context.Background())
		_ = tel.Shutdown(context.Background())
		return nil, err
	}
	a.telemetry = tel
	return a, nil
}

// newDeployed composes the deployed app on open backends. The caller closes
// them when it fails.
func newDeployed(ctx context.Context, cfg config.Config, b *backends.Backends, version string, logger *slog.Logger) (*App, error) {
	db, queue := b.DB, b.Jobs
	if err := db.ClaimDeployed(ctx); err != nil {
		return nil, err
	}
	notifySvc := notify.New(db, notify.Options{Jobs: queue, Logger: logger, Teams: cfg.Teams.Enabled})
	pushKeys, err := notifySvc.EnsureKeys(ctx, generatePushKeys)
	if err != nil {
		return nil, fmt.Errorf("push keys: %w", err)
	}
	notifySvc.RegisterDelivery(newPushSender(cfg.BaseURL, pushKeys))
	// Deployed mode serves public links; local mode (OpenLocal)
	// leaves public reads off. Team audiences follow [teams] enabled.
	postSvc := posts.NewService(db, b.Search, posts.Options{
		PublicReads: true, Teams: cfg.Teams.Enabled, Events: publishEvents(notifySvc.PostPublishedTx),
		Blobs: b.Blobs, Jobs: queue,
	})
	postSvc.RegisterFileCleanup()
	postSvc.RegisterUploadCleanup()
	// Teams follow [teams] enabled; off, identity refuses every multi-team
	// operation and keeps the rows. Removing a member can delete their
	// private posts in the removal transaction.
	idSvc := identity.NewService(db, identity.Options{Teams: cfg.Teams.Enabled, MemberContent: memberContent{postSvc}, RateLimit: cfg.RateLimit.Enabled})
	signupSettings, err := idSvc.Settings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	mediaSvc := newMedia(b)
	mediaSvc.RegisterCleanup()
	onboard := onboarding.New(idSvc, postSvc)

	n, err := postSvc.RerenderStale(ctx)
	if err != nil {
		return nil, fmt.Errorf("rerender stale posts: %w", err)
	}
	if n > 0 {
		logger.Info("re-rendered stale posts", "count", n)
	}

	needsSetup, err := idSvc.NeedsSetup(ctx)
	if err != nil {
		return nil, fmt.Errorf("check accounts: %w", err)
	}
	if needsSetup {
		if err := logSetupLink(ctx, idSvc, cfg.BaseURL, logger); err != nil {
			return nil, err
		}
	}
	logSettings(logger, signupSettings)
	// [teams] applies from start; every replica must log the same value.
	logger.Info("teams configuration", "enabled", cfg.Teams.Enabled)
	logger.Info("rate limit configuration", "enabled", cfg.RateLimit.Enabled)

	a := &App{
		cfg: cfg, backends: b, ids: idSvc, logger: logger,
		server: server.New(server.Options{Ping: db.Ping, Drain: cfg.Server.ShutdownDrain, BaseURL: cfg.BaseURL, Logger: logger}),
	}
	site := ui.Site{Name: cfg.Site.Name, Description: cfg.Site.Description, BaseURL: cfg.BaseURL,
		PrivacyURL: cfg.Site.PrivacyURL, TermsURL: cfg.Site.TermsURL, DevIcon: cfg.Site.Icon == config.SiteIconDev, Build: ui.BuildID(version)}
	var googleAuth account.GoogleAuth
	if cfg.GoogleConfigured() {
		googleAuth = google.New(google.Config{
			ClientID: cfg.Auth.Google.ClientID, ClientSecret: cfg.Auth.Google.ClientSecret.Reveal(),
			RedirectURL: cfg.BaseURL + "/auth/google/callback",
		})
	} else {
		logger.Warn("Google sign-in not configured ([auth.google] client_id, client_secret); only password accounts can sign in")
		warnNoSignup(logger, signupSettings)
	}
	auth := authn.New(idSvc, authn.Options{Secure: site.Secure(), CookieNamespace: cfg.Server.CookieNamespace,
		TrustedProxies: cfg.RateLimit.TrustedProxies, Logger: logger})
	oauth, err := oauthserver.New(ctx, oauthserver.Options{Identity: idSvc, Auth: auth, Site: site, CookieNamespace: cfg.Server.CookieNamespace, Logger: logger, Teams: cfg.Teams.Enabled})
	if err != nil {
		return nil, fmt.Errorf("initialize OAuth: %w", err)
	}

	mux := http.NewServeMux()
	oauth.Register(mux)
	ui.Register(mux)
	ui.RegisterPWA(mux, site, cfg.Teams.Enabled)
	media.NewHTTP(mediaSvc, logger).Register(mux)
	reader := web.New(web.Options{
		Posts: postSvc, Media: mediaSvc, Identity: idSvc, Site: site, Logger: logger,
		OpenAIAppsChallenge: cfg.OpenAI.AppsChallenge,
	})
	reader.Register(mux)
	account.New(account.Options{
		Identity:      idSvc,
		Posts:         postSvc,
		Notify:        notifySvc,
		PushPublicKey: pushKeys.Public,
		Onboarding:    onboard,
		Google:        googleAuth,
		Auth:          auth,
		Site:          site,
		Logger:        logger,
	}).Register(mux)
	admin.New(admin.Options{
		Identity:   idSvc,
		Posts:      postSvc,
		Media:      mediaSvc,
		Onboarding: onboard,
		Auth:       auth,
		Site:       site,
		Logger:     logger,
	}).Register(mux)
	mcpOpts := mcpserver.Options{
		Posts:               postSvc,
		Media:               mediaSvc,
		OAuthTokens:         oauth.TokenVerifier(),
		ResourceMetadataURL: oauth.ResourceMetadataURL(),
		BaseURL:             cfg.BaseURL,
		SiteDescription:     cfg.Site.Description,
		Version:             version,
		Logger:              logger,
	}
	if cfg.Teams.Enabled {
		// Agents read their team and see team visibility only while teams are on.
		mcpOpts.Teams = idSvc
	}
	mux.Handle("/mcp", mcpserver.New(mcpOpts))
	a.server.Register(mux)

	a.handler = telemetry.Handler(auth.Middleware(telemetry.Route(mux)))
	a.server.SetReady(true)
	return a, nil
}

// Handler returns the root HTTP handler.
func (a *App) Handler() http.Handler { return a.handler }

// Close stops the job queue, closes the blob store and the database, then
// flushes and stops telemetry. It is safe to call more than once and after
// Run.
func (a *App) Close() error {
	err := a.backends.Close(context.Background())
	return errors.Join(err, a.telemetry.Shutdown(context.Background()))
}

// Run serves HTTP on cfg.Server.Addr until ctx is cancelled, then stops admission,
// drains in-flight requests and closes the database.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.cfg.Server.Addr)
	if err != nil {
		a.Close()
		return fmt.Errorf("listen: %w", err)
	}
	return a.Serve(ctx, ln)
}

// Serve is Run on an existing listener; it takes ownership of ln.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	// Jobs (notification deliveries) stop after the server drains and before
	// the blob store and database close; unfinished jobs stay queued.
	defer func() {
		if err := a.Close(); err != nil {
			a.logger.Warn("close storage", "err", err)
		}
	}()
	if err := a.backends.Start(ctx); err != nil {
		_ = ln.Close()
		return err
	}

	// The settings refresher, likewise, stops before the database closes.
	refreshCtx, stopRefresh := context.WithCancel(context.Background())
	refreshDone := make(chan struct{})
	go func() {
		defer close(refreshDone)
		a.ids.RunSettingsRefresh(refreshCtx, settingsRefresh, a.settingsChanged, func(err error) {
			a.logger.Warn("refresh settings", "err", err)
		})
	}()
	defer func() {
		stopRefresh()
		<-refreshDone
	}()

	return a.server.Serve(ctx, ln, a.handler)
}

// settingsChanged logs settings an admin changed in Admin.
func (a *App) settingsChanged(v identity.Settings) {
	a.logger.Info("signup settings changed in Admin")
	logSettings(a.logger, v)
	if !a.cfg.GoogleConfigured() {
		warnNoSignup(a.logger, v)
	}
}

// logSettings reports how invited people can create accounts. Password
// signup on is a warning, so it is never on by surprise (it defaults on).
func logSettings(logger *slog.Logger, v identity.Settings) {
	if v.PasswordSignup {
		logger.Warn("password signup is on; change it in Admin > Settings")
	} else {
		logger.Info("password signup is off; change it in Admin > Settings")
	}
}

// warnNoSignup warns, when Google sign-in is not configured, that without
// password signup invited people cannot create accounts.
func warnNoSignup(logger *slog.Logger, v identity.Settings) {
	if !v.PasswordSignup {
		logger.Warn("Google sign-in not configured and password signup is off; invited people cannot create accounts")
	}
}

// logSetupLink issues a setup link while no account exists and logs it. Each
// boot replaces the link, so restarting recovers a lost one; replicas
// starting together share the link one of them issued (identity's
// SetupTokenReuse), and only that one logs it. Another replica finishing
// setup first is not an error.
func logSetupLink(ctx context.Context, ids *identity.Service, baseURL string, logger *slog.Logger) error {
	l, err := ids.EnsureSetupToken(ctx)
	switch {
	case errors.Is(err, identity.ErrSetupDone):
		return nil
	case err != nil:
		return fmt.Errorf("issue setup token: %w", err)
	case l.Token == "":
		logger.Warn("no accounts yet; another server just logged the setup link", "expires", l.ExpiresAt)
	default:
		logger.Warn("no accounts yet; open this URL to create the first admin",
			"url", baseURL+"/setup?token="+url.QueryEscape(l.Token), "expires", l.ExpiresAt)
	}
	return nil
}
