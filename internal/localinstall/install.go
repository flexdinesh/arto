package localinstall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/agentsetup"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/localskills"
	"github.com/flexdinesh/arto/internal/releaseartifact"
	"github.com/flexdinesh/arto/internal/store"
)

// Installer operates in one user profile and only on this build identity.
type Installer struct {
	Home     string
	Build    localservice.Build
	Out, Err io.Writer
}

type Options struct {
	From, Version      string
	Headless, Download bool
	Update             bool
}

type record struct {
	Build     localservice.Build
	Desktop   bool
	Launcher  string
	Paths     localservice.Paths
	Schema    int
	Archive   string
	AppDigest string
}

type transaction struct {
	Next    *record
	Stage   string
	Restart bool
	Keep    bool
}

type state struct {
	Version int
	Current *record      `json:",omitempty"`
	Pending *transaction `json:",omitempty"`
}

func (i Installer) valid() error {
	if os.Geteuid() == 0 {
		return errors.New("run the Arto installer as your regular user")
	}
	if i.Build.Identity != "arto" && i.Build.Identity != "arto-dev" {
		return fmt.Errorf("unknown Arto identity %q", i.Build.Identity)
	}
	if !filepath.IsAbs(i.Home) || filepath.Clean(i.Home) != i.Home || i.Home == "/" || strings.ContainsAny(i.Home, "\r\n\x00") {
		return errors.New("HOME must name an absolute user directory")
	}
	return nil
}

func (i Installer) locked(apply func(*state) error) error {
	if err := i.valid(); err != nil {
		return err
	}
	root := localservice.InstallRoot(i.Home, i.Build.Identity)
	lock, err := installLock(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	s, err := readState(root)
	if err != nil {
		return err
	}
	if err := i.validateRecord(s.Current); err != nil {
		return err
	}
	if p := s.Pending; p != nil {
		if err := i.validateRecord(p.Next); err != nil {
			return err
		}
		switch {
		case p.Next == nil && (s.Current == nil || !ownedStage(p.Stage) || p.Keep):
			return errors.New("invalid Arto uninstall journal")
		case p.Next != nil && (!ownedStage(p.Stage) || s.Current != nil && p.Next.Desktop != s.Current.Desktop):
			return errors.New("invalid Arto activation journal")
		}
	}
	return apply(&s)
}

func (i Installer) validateRecord(r *record) error {
	if r == nil {
		return nil
	}
	if r.Build.Identity != i.Build.Identity || r.Build.Version == "" || r.Build.Protocol < 1 ||
		r.Schema < 1 || !validDigest(r.Archive) || !validDigest(r.AppDigest) {
		return errors.New("invalid Arto install record")
	}
	paths, err := localservice.Resolve(i.Build.Identity)
	if err != nil {
		return err
	}
	l := installLayout(i.Home, i.Build.Identity, r.Desktop)
	if r.Paths != paths || !r.Desktop && r.Launcher != "" {
		return fmt.Errorf("this installation uses service definition %s and data %s; use its original XDG environment", r.Paths.Definition, r.Paths.DataDir)
	}
	if r.Desktop {
		reg, err := newDesktopRegistration(i.Home, i.Build.Identity, l.app)
		if err != nil {
			return err
		}
		if r.Launcher != reg.LauncherPath {
			return fmt.Errorf("this installation uses launcher %s; use its original XDG environment", r.Launcher)
		}
	}
	return nil
}

func (i Installer) Install(ctx context.Context, opts Options) error {
	if err := i.valid(); err != nil {
		return err
	}
	m, err := releaseartifact.Load(opts.From)
	if err != nil {
		return fmt.Errorf("verify release: %w", err)
	}
	if buildOf(m) != i.Build || opts.Version != "" && m.Version != opts.Version ||
		opts.Download && m.Channel != "stable" {
		return errors.New("release does not match the bootstrap CLI, requested version or channel")
	}
	thin, err := m.Select("cli", runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	if err := verifyBootstrap(thin); err != nil {
		return err
	}
	return i.locked(func(s *state) error {
		if err := i.recover(ctx, s); err != nil {
			return err
		}
		if opts.Update && s.Current == nil {
			return errors.New("use scripts/install.sh to install Arto before updating")
		}
		desktop := !opts.Headless
		if s.Current != nil {
			desktop = s.Current.Desktop
			if desktop && opts.Headless {
				return errors.New("uninstall the Arto desktop before switching to headless")
			}
		}
		l := installLayout(i.Home, i.Build.Identity, desktop)
		paths, err := localservice.Resolve(i.Build.Identity)
		if err != nil {
			return err
		}
		return i.installRelease(ctx, l, paths, s, m, opts)
	})
}

func (i Installer) installRelease(ctx context.Context, l layout, paths localservice.Paths, s *state, m releaseartifact.Manifest, opts Options) error {
	kind := "cli"
	if l.desktop {
		kind = "desktop"
	}
	archive, err := m.Select(kind, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	if err := installDir(filepath.Dir(l.app), true); err != nil {
		return err
	}
	if err := l.checkLink(); err != nil {
		return err
	}
	if err := checkApp(l.app, s.Current); err != nil {
		return err
	}
	var reg desktopRegistration
	if l.desktop {
		reg, err = newDesktopRegistration(i.Home, i.Build.Identity, l.app)
		if err != nil {
			return err
		}
		if err := reg.Check(); err != nil {
			return err
		}
	}
	schema, err := store.SQLiteSupportedSchema()
	if err != nil {
		return err
	}
	db, err := localDatabase(paths.DataDir)
	if err != nil {
		return err
	}
	if err := checkSchema(ctx, db, i.Build.Version, schema); err != nil {
		return err
	}
	stage, err := i.stage(ctx, m, archive, l, opts)
	if err != nil {
		return err
	}
	defer func() {
		if s.Pending == nil || s.Pending.Stage != filepath.Base(stage) {
			_ = os.RemoveAll(stage)
		}
	}()
	updating := s.Current != nil
	if updating && *s.Current == (record{
		Build: i.Build, Desktop: l.desktop, Launcher: reg.LauncherPath, Paths: paths,
		Schema: schema, Archive: archive.SHA256, AppDigest: s.Current.AppDigest,
	}) {
		if err := l.publishLink(); err != nil {
			return err
		}
		if l.desktop {
			if err := reg.Install(ctx); err != nil {
				return err
			}
		}
		fmt.Fprintf(i.Out, "Arto %s is already installed.\n", i.Build.Version)
		err := i.removeLegacySkills()
		fmt.Fprint(i.Out, agentsetup.InstallNotice(i.Build.Identity, updating))
		return err
	}
	digest, err := appDigest(stagedApp(l, stage), true)
	if err != nil {
		return err
	}
	if err := errors.Join(syncDir(stage), syncDir(filepath.Dir(stage))); err != nil {
		return err
	}
	r := &record{
		Build: i.Build, Desktop: l.desktop, Launcher: reg.LauncherPath, Paths: paths,
		Schema: schema, Archive: archive.SHA256, AppDigest: digest,
	}
	return i.maintain(ctx, l, r, func(service *localservice.Maintenance) error {
		p := &transaction{Next: r, Stage: filepath.Base(stage), Restart: service.WasRunning()}
		s.Pending = p
		if err := s.save(l.root); err != nil {
			return err
		}
		if err := service.Stop(); err != nil {
			return err
		}
		// Recheck after the old service has released the database.
		if err := checkSchema(ctx, db, r.Build.Version, r.Schema); err != nil {
			return i.failActivation(ctx, l, s, reg, service, err)
		}
		if err := placeApp(l, s.Current, p, r); err != nil {
			return i.failActivation(ctx, l, s, reg, service, err)
		}
		if err := i.activate(ctx, l, s, reg, service); err != nil {
			return i.failActivation(ctx, l, s, reg, service, err)
		}
		p.Keep = true
		if err := s.save(l.root); err != nil {
			return err
		}
		skillErr := i.removeLegacySkills()
		if err := finish(l, s, r); err != nil {
			return errors.Join(skillErr, err)
		}
		mode := "headless"
		if l.desktop {
			mode = "desktop"
		}
		fmt.Fprintf(i.Out, "Installed Arto %s (%s). CLI: %s\n", r.Build.Version, mode, l.link)
		if !slices.Contains(filepath.SplitList(os.Getenv("PATH")), filepath.Dir(l.link)) {
			fmt.Fprintf(i.Out, "Add %s to PATH to run %s by name.\n", filepath.Dir(l.link), r.Build.Identity)
		}
		if !service.ManagerAvailable() {
			fmt.Fprintf(i.Err, "arto: user service manager unavailable. Run %s service run for foreground use.\n", l.link)
		}
		fmt.Fprint(i.Out, agentsetup.InstallNotice(r.Build.Identity, updating))
		return skillErr
	})
}

func (i Installer) maintain(ctx context.Context, l layout, r *record, fn func(*localservice.Maintenance) error) error {
	if l.desktop {
		guard, err := localservice.LockDesktopInstall(i.Home, i.Build.Identity)
		if err != nil {
			return err
		}
		defer guard.Close()
	}
	return localservice.NewController(r.Paths, r.Build, l.cli).Maintain(ctx, fn)
}

func (i Installer) activate(ctx context.Context, l layout, s *state, reg desktopRegistration, service *localservice.Maintenance) error {
	r := s.Pending.Next
	if err := l.publishLink(); err != nil {
		return err
	}
	if l.desktop {
		if err := reg.Install(ctx); err != nil {
			return err
		}
	}
	if err := service.Register(); err != nil {
		return err
	}
	path, err := localDatabase(r.Paths.DataDir)
	if err != nil {
		return err
	}
	if path == "" {
		// Postgres migrates when the service starts.
		if s.Pending.Restart {
			return startVersion(service, r)
		}
		return nil
	}
	version, err := store.InspectSQLiteSchema(ctx, path)
	if err != nil {
		return recoveryError(path, r.Build.Version, version, err)
	}
	if version > 0 && version < r.Schema {
		db, err := store.OpenSQLite(ctx, path)
		if err != nil {
			return recoveryError(path, r.Build.Version, version, err)
		}
		if err := db.Close(); err != nil {
			return err
		}
	}
	if s.Pending.Restart {
		return startVersion(service, r)
	}
	return nil
}

func startVersion(service *localservice.Maintenance, r *record) error {
	instance, err := service.Start()
	if err != nil {
		return err
	}
	if instance.Build != r.Build {
		return fmt.Errorf("service started as %v; expected %v", instance.Build, r.Build)
	}
	return nil
}

// removeLegacySkills removes the unedited skill copies an earlier installer
// placed. Users install the skill with agentsetup.SkillCommand instead.
func (i Installer) removeLegacySkills() error {
	result, err := localskills.RemoveLegacy(i.Home, i.Build.Identity)
	for _, change := range result.Changes {
		fmt.Fprintln(i.Out, change)
	}
	for _, warning := range result.Warnings {
		fmt.Fprintln(i.Err, "arto:", warning)
	}
	return err
}

func checkApp(path string, installed *record) error {
	got, err := appDigest(path, false)
	if err != nil {
		return err
	}
	if got != recordDigest(installed) {
		return fmt.Errorf("application at %s is missing, edited or belongs to another installation", path)
	}
	return nil
}

func recordDigest(r *record) string {
	if r == nil {
		return ""
	}
	return r.AppDigest
}

// localDatabase returns the SQLite file the local service opens: the
// data directory's config.toml [storage.data] path (default arto.db). It is
// empty for a Postgres backend, which has no file to inspect or snapshot: the
// store refuses a schema newer than the build at startup instead.
func localDatabase(dataDir string) (string, error) {
	cfg, _, err := config.ReadLocal(dataDir, os.LookupEnv)
	if err != nil {
		return "", err
	}
	if cfg.Storage.Data.Backend == config.DataPostgres {
		return "", nil
	}
	return cfg.Storage.Data.Path, nil
}

// checkSchema verifies the SQLite file at path (none for Postgres) is no
// newer than the build supports.
func checkSchema(ctx context.Context, path, version string, supported int) error {
	if path == "" {
		return nil
	}
	current, err := store.InspectSQLiteSchema(ctx, path)
	if err == nil && current > supported {
		err = fmt.Errorf("SQLite schema %d is newer than this build supports (%d)", current, supported)
	}
	if err != nil {
		return recoveryError(path, version, current, err)
	}
	return nil
}

func recoveryError(path, version string, schema int, cause error) error {
	backups := filepath.Join(filepath.Dir(path), "backups")
	snapshot := ""
	entries, _ := os.ReadDir(backups)
	prefix := fmt.Sprintf("arto-schema%d-", schema)
	var latest time.Time
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), prefix) || !strings.HasSuffix(entry.Name(), ".db") {
			continue
		}
		info, err := entry.Info()
		if err == nil && (snapshot == "" || info.ModTime().After(latest)) {
			snapshot, latest = filepath.Join(backups, entry.Name()), info.ModTime()
		}
	}
	location := "snapshots directory " + backups
	if snapshot != "" {
		location = "latest snapshot for this schema " + snapshot
	}
	return fmt.Errorf("release %s, database %s (schema %d), %s. See https://github.com/flexdinesh/arto/blob/main/docs/install.md#recovery: %w", version, path, schema, location, cause)
}

func (i Installer) stage(ctx context.Context, m releaseartifact.Manifest, archive releaseartifact.Artifact, l layout, opts Options) (dir string, err error) {
	dir, err = os.MkdirTemp(filepath.Dir(l.app), ".arto-activation-")
	if err != nil {
		return "", err
	}
	staged := dir
	defer func() {
		if err != nil {
			_ = os.RemoveAll(staged)
		}
	}()
	payload := filepath.Join(dir, "payload")
	if err := os.Mkdir(payload, 0o700); err != nil {
		return "", err
	}
	assets := opts.From
	if _, err := os.Lstat(filepath.Join(assets, archive.Name)); errors.Is(err, fs.ErrNotExist) && opts.Download {
		assets, err = os.MkdirTemp("", "arto-assets-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(assets)
		if err := fetchAsset(ctx, assets, m.Version, archive.Name, releaseartifact.ArchiveLimit); err != nil {
			return "", err
		}
	}
	if err := m.Stage(assets, archive, payload); err != nil {
		return "", fmt.Errorf("verify %s: %w", archive.Name, err)
	}
	app := stagedApp(l, dir)
	if l.desktop {
		top, _, _ := strings.Cut(archive.CLI.Path, "/")
		if err := os.Rename(filepath.Join(payload, top), app); err != nil {
			return "", err
		}
		if err := prepareDesktop(ctx, app, i.Build); err != nil {
			return "", err
		}
	} else {
		bin := filepath.Join(app, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			return "", err
		}
		cli := filepath.Join(payload, filepath.FromSlash(archive.CLI.Path))
		if err := os.Rename(cli, filepath.Join(bin, i.Build.Identity)); err != nil {
			return "", err
		}
		if err := os.Rename(filepath.Join(filepath.Dir(cli), "THIRD-PARTY-NOTICES.txt"), filepath.Join(app, "THIRD-PARTY-NOTICES.txt")); err != nil {
			return "", err
		}
	}
	if err := os.RemoveAll(payload); err != nil {
		return "", err
	}
	return dir, nil
}

func stagedApp(l layout, stage string) string { return filepath.Join(stage, filepath.Base(l.app)) }

func buildOf(m releaseartifact.Manifest) localservice.Build {
	return localservice.Build{Identity: m.Identity, Version: m.Version, Commit: m.Commit, Protocol: m.Protocol}
}
