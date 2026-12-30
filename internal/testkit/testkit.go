// Package testkit builds real domain services on fresh databases for tests,
// with a controllable clock and helpers for users, sessions, personas, posts
// and images. It has no HTTP: each adapter keeps its own request helpers.
package testkit

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/backends"
	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

// Password is the password Admin sets up the first account with.
const Password = "correct horse battery staple"

// CheapHash keeps argon2id fast in tests.
var CheapHash = identity.HashParams{Memory: 64, Time: 1, Threads: 1}

// Clock is a fake clock that only moves when told to. Safe for concurrent use.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock returns a clock stopped at t0.
func NewClock(t0 time.Time) *Clock { return &Clock{t: t0} }

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// Options configures New and NewSQLite. The zero value uses fresh backends
// (a fresh database and in-memory blob store), the default image limit and
// a clock at 2026-01-01 UTC.
type Options struct {
	// Backends are used instead of fresh ones, e.g. an app's open backends;
	// their engine must match the constructor's. The caller closes them.
	Backends      *backends.Backends
	Start         time.Time
	MaxImageBytes int64
	// Teams turns on multiple teams, team visibility and team publish
	// notifications in deployed envs, wired as deployed composition does
	// ([teams] enabled). Local envs
	// ignore it.
	Teams bool
}

// Env is a set of real services sharing one database and clock.
type Env struct {
	DB    *store.DB
	Clock *Clock
	// Engine names the database engine: "postgres" or "sqlite". Use it only
	// for engine-specific setup (raw SQL); branch on Local for mode behavior.
	Engine string
	// Local is the product mode: local (public reads off, credential-free
	// owners) or deployed (public reads on, accounts through Identity).
	Local bool
	// SQLitePath is the database file of a fresh SQLite env, else empty.
	SQLitePath string
	// Search is the engine's posts.SearchIndex, for building more services.
	Search   posts.SearchIndex
	Identity *identity.Service
	Posts    *posts.Service
	Media    *media.Service
	// Blobs is Media's blob store: a fresh in-memory store per Env unless
	// Options.Backends is set.
	Blobs  *blob.Store
	Notify *notify.Service
	// Jobs is the backends' unstarted queue on DB (stopped when the test
	// ends, for fresh backends). Tests register workers and start it when
	// they need jobs to run.
	Jobs *jobs.Queue

	ownerMu    sync.Mutex
	firstAdmin identity.User
	// reopen opens the env's fresh database again, else nil.
	reopen func(t testing.TB) *store.DB
}

// Each runs fn as a parallel "sqlite" subtest against a local env on SQLite
// (NewSQLite). Domain and adapter tests use it by default: SQLite runs in
// process, with no container. Use EachEngine for the Postgres-required set
// (ADR 0032).
func Each(t *testing.T, fn func(t *testing.T, env *Env)) {
	t.Helper()
	EachWith(t, Options{}, fn)
}

// EachWith is Each with options. o.Backends must be nil: the subtest gets a
// fresh database.
func EachWith(t *testing.T, o Options, fn func(t *testing.T, env *Env)) {
	t.Helper()
	needFresh(t, o)
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		fn(t, NewSQLite(t, o))
	})
}

// EachDeployed runs fn as a parallel "sqlite" subtest against a deployed env
// on SQLite (NewDeployedSQLite). Tests of deployed behavior (accounts,
// sessions, OAuth, push, public reads) use it by default.
func EachDeployed(t *testing.T, fn func(t *testing.T, env *Env)) {
	t.Helper()
	EachDeployedWith(t, Options{}, fn)
}

// EachDeployedWith is EachDeployed with options. o.Backends must be nil:
// the subtest gets a fresh database.
func EachDeployedWith(t *testing.T, o Options, fn func(t *testing.T, env *Env)) {
	t.Helper()
	needFresh(t, o)
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		fn(t, NewDeployedSQLite(t, o))
	})
}

// EachEngine runs fn as parallel subtests against a deployed env on
// Postgres (New) and a local env on SQLite (NewSQLite). Only the
// Postgres-required set uses it: capability contracts and invariants under
// concurrent writers (ADR 0032).
func EachEngine(t *testing.T, fn func(t *testing.T, env *Env)) {
	t.Helper()
	EachEngineWith(t, Options{}, fn)
}

// EachEngineWith is EachEngine with options for both envs. o.Backends must
// be nil: each subtest gets a fresh database.
func EachEngineWith(t *testing.T, o Options, fn func(t *testing.T, env *Env)) {
	t.Helper()
	needFresh(t, o)
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		fn(t, New(t, o))
	})
	EachWith(t, o, fn)
}

// EachEngineDeployed runs fn as parallel subtests against a deployed env on
// Postgres (New) and one on SQLite (NewDeployedSQLite). Only the
// Postgres-required set uses it (ADR 0032).
func EachEngineDeployed(t *testing.T, fn func(t *testing.T, env *Env)) {
	t.Helper()
	EachEngineDeployedWith(t, Options{}, fn)
}

// EachEngineDeployedWith is EachEngineDeployed with options for both envs.
// o.Backends must be nil: each subtest gets a fresh database.
func EachEngineDeployedWith(t *testing.T, o Options, fn func(t *testing.T, env *Env)) {
	t.Helper()
	needFresh(t, o)
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		fn(t, New(t, o))
	})
	EachDeployedWith(t, o, fn)
}

func needFresh(t *testing.T, o Options) {
	t.Helper()
	if o.Backends != nil {
		t.Fatal("testkit: Each* needs a nil Options.Backends; each subtest gets a fresh database")
	}
}

// New builds the deployed-mode services (public reads on) on Postgres.
// Fresh backends are closed when t ends.
func New(t testing.TB, o Options) *Env {
	t.Helper()
	b := o.Backends
	var reopen func(testing.TB) *store.DB
	if b == nil {
		url := storetest.URL(t)
		b = open(t, config.Data{Backend: config.DataPostgres, URL: config.NewSecret(url), MaxConns: 6})
		reopen = func(t testing.TB) *store.DB { return storetest.OpenURL(t, url) }
	}
	env := newDeployedEnv(b, o)
	env.Engine = "postgres"
	env.reopen = reopen
	return env
}

// NewDeployedSQLite builds the deployed-mode services (public reads on) on
// a SQLite database. Fresh backends are closed when t ends.
func NewDeployedSQLite(t testing.TB, o Options) *Env {
	t.Helper()
	b, path := sqliteBackends(t, o)
	env := newDeployedEnv(b, o)
	env.Engine = "sqlite"
	env.setSQLitePath(path)
	return env
}

func newDeployedEnv(b *backends.Backends, o Options) *Env {
	env := newContentEnv(b, o, true)
	env.Identity = identity.NewService(b.DB, identity.Options{
		Now: env.Clock.Now, HashParams: CheapHash, Teams: o.Teams, MemberContent: memberContent{env.Posts},
	})
	env.Notify = notify.New(b.DB, notify.Options{Jobs: env.Jobs, Now: env.Clock.Now, Teams: o.Teams})
	return env
}

// Reopen opens the env's fresh database again with its own pools, as a
// restarted process would, closed when t ends. Envs built on
// Options.Backends cannot reopen.
func (e *Env) Reopen(t testing.TB) *store.DB {
	t.Helper()
	if e.reopen == nil {
		t.Fatal("testkit: Reopen needs an env on a fresh database")
	}
	return e.reopen(t)
}

// NewSQLite builds the local-mode content services (public reads off) on a
// SQLite database. Use Owner or LocalOwner to create owners as needed.
func NewSQLite(t testing.TB, o Options) *Env {
	t.Helper()
	b, path := sqliteBackends(t, o)
	env := newContentEnv(b, o, false)
	env.Engine = "sqlite"
	env.Local = true
	env.setSQLitePath(path)
	return env
}

// sqliteBackends returns o.Backends, or fresh backends on a new SQLite file
// and that file's path.
func sqliteBackends(t testing.TB, o Options) (*backends.Backends, string) {
	t.Helper()
	if o.Backends != nil {
		return o.Backends, ""
	}
	path := storetest.SQLitePath(t)
	return open(t, config.Data{Backend: config.DataSQLite, Path: path}), path
}

func (e *Env) setSQLitePath(path string) {
	e.SQLitePath = path
	if path != "" {
		e.reopen = func(t testing.TB) *store.DB { return storetest.OpenSQLitePath(t, path) }
	}
}

// open opens backends on data and a fresh in-memory blob store, closed when
// t ends: the queue stops before the blob store and database close.
func open(t testing.TB, data config.Data) *backends.Backends {
	t.Helper()
	files := config.Files{Backend: config.FilesMemory}
	b, err := backends.Open(context.Background(), config.Storage{Data: data, Files: files}, nil)
	if err != nil {
		t.Fatalf("testkit: open backends: %v", err)
	}
	t.Cleanup(func() {
		if err := b.Close(context.Background()); err != nil {
			t.Errorf("testkit: close backends: %v", err)
		}
	})
	return b
}

func newContentEnv(b *backends.Backends, o Options, publicReads bool) *Env {
	if o.Start.IsZero() {
		o.Start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	c := NewClock(o.Start)
	return &Env{
		DB:     b.DB,
		Clock:  c,
		Search: b.Search,
		Jobs:   b.Jobs,
		Blobs:  b.Blobs,
		Posts:  posts.NewService(b.DB, b.Search, posts.Options{Now: c.Now, PublicReads: publicReads, Teams: publicReads && o.Teams, Blobs: b.Blobs, Jobs: b.Jobs}),
		Media: media.NewService(b.DB, media.Options{
			Now: c.Now, MaxBytes: o.MaxImageBytes, Blobs: b.Blobs, Jobs: b.Jobs, RetainBlobs: b.DB.HasUpgradeSnapshots,
		}),
	}
}

// LocalOwner inserts a credential-free owner on either engine.
func (e *Env) LocalOwner(t testing.TB, id, name string) identity.User {
	t.Helper()
	at := e.Clock.Now().UTC().Truncate(time.Microsecond)
	storetest.InsertOwner(t, e.DB, id, name, at)
	return identity.User{ID: id, DisplayName: name, CreatedAt: at}
}

// Owner creates a content owner the way the env's mode does: a local env
// inserts a credential-free owner with handle as its id; a deployed env makes
// the first owner the admin (Admin, handle@example.com) and later ones
// members it invites (Member). It has no persona.
func (e *Env) Owner(t testing.TB, handle, name string) identity.User {
	t.Helper()
	if e.Local {
		return e.LocalOwner(t, handle, name)
	}
	e.ownerMu.Lock()
	defer e.ownerMu.Unlock()
	email := handle + "@example.com"
	if e.firstAdmin.ID == "" {
		e.firstAdmin = e.Admin(t, email, name)
		return e.firstAdmin
	}
	return e.Member(t, e.firstAdmin, email, name)
}

// SetupToken issues a fresh setup token (replacing any earlier one) and
// returns it.
func (e *Env) SetupToken(t testing.TB) string {
	t.Helper()
	l, err := e.Identity.ReissueSetupToken(context.Background())
	if err != nil {
		t.Fatalf("testkit: ReissueSetupToken: %v", err)
	}
	return l.Token
}

// InstallationTeamName is the name Admin gives the installation team; its
// id is store.DefaultTeamID and its slug is derived from the name
// ("default-team"). Read the slug from InstallationTeam, never hard-code it.
const InstallationTeamName = "Default team"

// Admin creates the first account through Setup with a fresh setup token,
// with the installation team named InstallationTeamName. It has no persona.
func (e *Env) Admin(t testing.TB, email, name string) identity.User {
	t.Helper()
	u, err := e.Identity.Setup(context.Background(), identity.SetupInput{
		Email: email, DisplayName: name, Password: Password, SetupToken: e.SetupToken(t),
		TeamName: InstallationTeamName,
	})
	if err != nil {
		t.Fatalf("testkit: Setup %s: %v", email, err)
	}
	return u
}

// Settings sets the instance settings as admin.
func (e *Env) Settings(t testing.TB, admin identity.User, v identity.Settings) {
	t.Helper()
	if err := e.Identity.UpdateSettings(context.Background(), admin.ID, v); err != nil {
		t.Fatalf("testkit: UpdateSettings: %v", err)
	}
}

// Google is the verified Google profile Member signs up with: its subject
// is derived from email.
func Google(email, name string) identity.GoogleProfile {
	return identity.GoogleProfile{Subject: "google-" + email, Email: email, EmailVerified: true, Name: name}
}

// InstallationTeam returns the installation team.
func (e *Env) InstallationTeam(t testing.TB) identity.Team {
	t.Helper()
	team, err := e.Identity.InstallationTeam(context.Background())
	if err != nil {
		t.Fatalf("testkit: InstallationTeam: %v", err)
	}
	return team
}

// Member creates a member of the installation team through an invitation
// from admin (the setup admin, or any instance admin with teams off)
// accepted with Google(email, name). It has no persona.
func (e *Env) Member(t testing.TB, admin identity.User, email, name string) identity.User {
	t.Helper()
	ctx := context.Background()
	_, token, err := e.Identity.InviteToTeam(ctx, admin.ID, e.InstallationTeam(t).ID, email, identity.TeamMember)
	if err != nil {
		t.Fatalf("testkit: InviteToTeam: %v", err)
	}
	u, err := e.Identity.Signup(ctx, identity.SignupInput{TeamInvite: token, Google: Google(email, name)})
	if err != nil {
		t.Fatalf("testkit: Signup %s: %v", email, err)
	}
	return u
}

// SharedTeam has admin create a team named name with the existing account
// owner as its admin, then adds members through owner's member
// invitations. The env needs Options.Teams.
func (e *Env) SharedTeam(t testing.TB, admin identity.User, name string, owner identity.User, members ...identity.User) identity.Team {
	t.Helper()
	res, err := e.Identity.CreateTeam(context.Background(), admin.ID, identity.CreateTeamInput{Name: name, AdminEmail: owner.Email})
	if err != nil {
		t.Fatalf("testkit: CreateTeam: %v", err)
	}
	for _, m := range members {
		e.JoinTeam(t, owner, res.Team.ID, m)
	}
	return res.Team
}

// JoinTeam has the team admin owner invite user into teamID as a member and
// user accept.
func (e *Env) JoinTeam(t testing.TB, owner identity.User, teamID string, user identity.User) {
	t.Helper()
	_, token, err := e.Identity.InviteToTeam(context.Background(), owner.ID, teamID, user.Email, identity.TeamMember)
	if err != nil {
		t.Fatalf("testkit: InviteToTeam: %v", err)
	}
	if _, err := e.Identity.AcceptTeamInvite(context.Background(), user.ID, token); err != nil {
		t.Fatalf("testkit: AcceptTeamInvite member: %v", err)
	}
}

// Session starts a web session for userID and returns its cookie token.
func (e *Env) Session(t testing.TB, userID string) string {
	t.Helper()
	s, err := e.Identity.StartSession(context.Background(), userID, "testkit")
	if err != nil {
		t.Fatalf("testkit: StartSession: %v", err)
	}
	return s.Token
}

// Persona creates a persona for ownerID.
func (e *Env) Persona(t testing.TB, ownerID, handle, name string) posts.Persona {
	t.Helper()
	p, err := e.Posts.CreatePersona(context.Background(), ownerID, posts.PersonaInput{Handle: handle, Name: name})
	if err != nil {
		t.Fatalf("testkit: CreatePersona %s: %v", handle, err)
	}
	return p
}

// Team is the installation team's id (store.DefaultTeamID), the team every
// owner the kit makes belongs to.
func (e *Env) Team() string { return store.DefaultTeamID }

// Actor is userID acting in the installation team.
func (e *Env) Actor(userID string) posts.Actor {
	return posts.Actor{UserID: userID, TeamID: e.Team()}
}

// MediaOwner is userID's media library in the installation team.
func (e *Env) MediaOwner(userID string) media.Owner {
	return media.Owner{TeamID: e.Team(), UserID: userID}
}

// Post creates a post. Actor.UserID and Persona must be set: the kit never
// picks an author. An empty Actor.TeamID is the installation team.
// BodyMarkdown defaults to "hello world".
func (e *Env) Post(t testing.TB, in posts.CreateInput) posts.Post {
	t.Helper()
	if in.Actor.UserID == "" || in.Persona == "" {
		t.Fatalf("testkit: Post needs Actor.UserID and Persona, got %q and %q", in.Actor.UserID, in.Persona)
	}
	if in.Actor.TeamID == "" {
		in.Actor.TeamID = e.Team()
	}
	if in.BodyMarkdown == "" {
		in.BodyMarkdown = "hello world"
	}
	if in.Title == "" && in.Filename == "" {
		in.Title = "Fixture artifact"
	}
	p, err := e.Posts.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("testkit: Create post: %v", err)
	}
	return p
}

// Image uploads a w×h PNG (see PNG) for o.
func (e *Env) Image(t testing.TB, o media.Owner, w, h int, alt string) media.Image {
	t.Helper()
	img, _, err := e.Media.Upload(context.Background(), o, media.UploadInput{Data: PNG(t, w, h), Alt: alt})
	if err != nil {
		t.Fatalf("testkit: Upload: %v", err)
	}
	return img
}

// PNG encodes a w×h image; equal sizes give identical bytes.
func PNG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("testkit: encode png: %v", err)
	}
	return buf.Bytes()
}

// memberContent wires the env's posts into identity as the app does.
type memberContent struct{ posts *posts.Service }

func (m memberContent) DeletePrivateByAuthorTx(ctx context.Context, tx *store.WriteTx, teamID, actorID, authorID string) (int, error) {
	return m.posts.DeletePrivateByAuthorTx(ctx, tx, posts.Actor{UserID: actorID, TeamID: teamID}, authorID)
}
