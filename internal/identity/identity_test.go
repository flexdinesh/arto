package identity_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

const (
	adminEmail = "admin@example.com"
	adminPW    = "admin password 1"
)

// fixtureStart is when a fixture's clock starts.
var fixtureStart = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type fixture struct {
	svc   *identity.Service
	db    *store.DB
	clock *testkit.Clock
}

// eachFixture runs fn as a parallel SQLite subtest
// (testkit.EachDeployedWith) with a fixture from newFixture.
func eachFixture(t *testing.T, opts identity.Options, fn func(t *testing.T, f fixture)) {
	t.Helper()
	testkit.EachDeployedWith(t, testkit.Options{Start: fixtureStart}, func(t *testing.T, env *testkit.Env) {
		fn(t, newFixture(t, env, opts))
	})
}

// eachEngineFixture is eachFixture on Postgres and SQLite
// (testkit.EachEngineDeployedWith), for invariants that must hold under
// concurrent writers on both engines (ADR 0032).
func eachEngineFixture(t *testing.T, opts identity.Options, fn func(t *testing.T, f fixture)) {
	t.Helper()
	testkit.EachEngineDeployedWith(t, testkit.Options{Start: fixtureStart}, func(t *testing.T, env *testkit.Env) {
		fn(t, newFixture(t, env, opts))
	})
}

// newFixture returns a service on env's database and clock, with cheap
// hashing unless opts sets HashParams.
func newFixture(t *testing.T, env *testkit.Env, opts identity.Options) fixture {
	t.Helper()
	opts.Now = env.Clock.Now
	if opts.HashParams == (identity.HashParams{}) {
		opts.HashParams = testkit.CheapHash
	}
	return fixture{svc: identity.NewService(env.DB, opts), db: env.DB, clock: env.Clock}
}

// setupToken issues a fresh setup token, replacing any earlier one.
func (f fixture) setupToken(t *testing.T) string {
	t.Helper()
	l, err := f.svc.ReissueSetupToken(context.Background())
	if err != nil {
		t.Fatalf("ReissueSetupToken: %v", err)
	}
	if l.Token == "" {
		t.Fatal("ReissueSetupToken returned no token")
	}
	return l.Token
}

func (f fixture) setup(t *testing.T) identity.User {
	t.Helper()
	u, err := f.svc.Setup(context.Background(), identity.SetupInput{
		Email: adminEmail, DisplayName: "Admin", Password: adminPW, SetupToken: f.setupToken(t),
		TeamName: "Default team",
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	return u
}

// settings sets the instance settings as admin.
func (f fixture) settings(t *testing.T, admin identity.User, v identity.Settings) {
	t.Helper()
	if err := f.svc.UpdateSettings(context.Background(), admin.ID, v); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
}

// otherService is a second Service on the fixture's database and clock, as
// another replica would be: its settings snapshot is its own.
func (f fixture) otherService() *identity.Service {
	return identity.NewService(f.db, identity.Options{Now: f.clock.Now, HashParams: testkit.CheapHash})
}

// otherLimited is otherService with rate limits on.
func (f fixture) otherLimited() *identity.Service {
	return identity.NewService(f.db, identity.Options{Now: f.clock.Now, HashParams: testkit.CheapHash, RateLimit: true})
}

// member creates a member of the installation team through an invitation
// for email accepted with testkit.Google(email, "Member").
func (f fixture) member(t *testing.T, admin identity.User, email string) identity.User {
	t.Helper()
	u, err := f.svc.Signup(context.Background(), identity.SignupInput{
		TeamInvite: f.invite(t, admin, email), Google: testkit.Google(email, "Member"),
	})
	if err != nil {
		t.Fatalf("Signup: %v", err)
	}
	return u
}

// invite creates a member invitation into the installation team for email
// and returns its token.
func (f fixture) invite(t *testing.T, admin identity.User, email string) string {
	t.Helper()
	_, token, err := f.svc.InviteToTeam(context.Background(), admin.ID, store.DefaultTeamID, email, identity.TeamMember)
	if err != nil {
		t.Fatalf("InviteToTeam: %v", err)
	}
	return token
}

// inviteActive reports whether the team invitation token can still be used.
func (f fixture) inviteActive(t *testing.T, token string) bool {
	t.Helper()
	_, err := f.svc.TeamInviteByToken(context.Background(), token)
	if err != nil && !errors.Is(err, identity.ErrInviteInvalid) {
		t.Fatalf("TeamInviteByToken: %v", err)
	}
	return err == nil
}

// count runs a count(*) query.
func (f fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := f.db.Read.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

// copyAdminPassword gives userID the admin's password hash directly in SQL,
// as an account from before members lost passwords would have.
func (f fixture) copyAdminPassword(t *testing.T, adminID, userID string) {
	t.Helper()
	if _, err := f.db.Write.ExecContext(context.Background(), `
		INSERT INTO password_credentials (user_id, hash, updated_at)
		SELECT $1, hash, updated_at FROM password_credentials WHERE user_id = $2`, userID, adminID); err != nil {
		t.Fatalf("copy password: %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM password_credentials WHERE user_id = $1`, userID); n != 1 {
		t.Fatalf("password rows for %s = %d, want 1", userID, n)
	}
}

func (f fixture) session(t *testing.T, userID string) identity.Session {
	t.Helper()
	s, err := f.svc.StartSession(context.Background(), userID, "test-agent")
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	return s
}

func (f fixture) lastSeen(t *testing.T, token string) time.Time {
	t.Helper()
	h := sha256.Sum256([]byte(token))
	var seen time.Time
	if err := f.db.Read.QueryRowContext(context.Background(),
		`SELECT last_seen_at FROM sessions WHERE token_hash = $1`, h[:]).Scan(store.ScanTime(&seen)); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	return seen
}

func (f fixture) storedHash(t *testing.T, userID string) string {
	t.Helper()
	var h string
	if err := f.db.Read.QueryRowContext(context.Background(),
		`SELECT hash FROM password_credentials WHERE user_id = $1`, userID).Scan(&h); err != nil {
		t.Fatalf("read hash: %v", err)
	}
	return h
}

func assertValidation(t *testing.T, err error, field string) {
	t.Helper()
	var ve *identity.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want ValidationError on %s", err, field)
	}
	if ve.Field != field {
		t.Fatalf("field = %q, want %q (%v)", ve.Field, field, err)
	}
}

func assertIs(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

func assertAuthenticated(t *testing.T, f fixture, token, wantID string) {
	t.Helper()
	u, err := f.svc.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if u.ID != wantID {
		t.Fatalf("Authenticate user = %q, want %q", u.ID, wantID)
	}
}

func assertAnonymous(t *testing.T, f fixture, token string) {
	t.Helper()
	_, err := f.svc.Authenticate(context.Background(), token)
	assertIs(t, err, identity.ErrNotFound)
}

func TestSetupCreatesAdminOnce(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()

		need, err := f.svc.NeedsSetup(ctx)
		if err != nil || !need {
			t.Fatalf("NeedsSetup = %v, %v; want true", need, err)
		}
		token := f.setupToken(t)
		u, err := f.svc.Setup(ctx, identity.SetupInput{
			Email: "  Admin@Example.com ", DisplayName: "  The   Admin ", Password: adminPW, SetupToken: token,
			TeamName: " Acme  crew ",
		})
		if err != nil {
			t.Fatalf("Setup: %v", err)
		}
		if u.Role != identity.RoleAdmin || !u.IsAdmin() {
			t.Errorf("role = %q, want admin", u.Role)
		}
		if u.Email != "Admin@Example.com" || u.DisplayName != "The Admin" {
			t.Errorf("user = %+v, want trimmed email and collapsed name", u)
		}
		if u.Disabled || u.EmailVerified || u.ID == "" || !u.CreatedAt.Equal(f.clock.Now()) {
			t.Errorf("user = %+v", u)
		}
		need, err = f.svc.NeedsSetup(ctx)
		if err != nil || need {
			t.Fatalf("NeedsSetup after setup = %v, %v; want false", need, err)
		}
		// Setup creates the installation team with the admin as its admin.
		team, err := f.svc.InstallationTeam(ctx)
		if err != nil || team.ID != store.DefaultTeamID || team.Name != "Acme  crew" || team.Slug != "acme-crew" || team.DefaultVisibility != "private" {
			t.Fatalf("InstallationTeam = %+v, %v", team, err)
		}
		if m, err := f.svc.MembershipByTeam(ctx, u.ID, team.ID); err != nil || !m.IsAdmin() {
			t.Fatalf("admin membership = %+v, %v", m, err)
		}
		if n := f.count(t, `SELECT count(*) FROM installation WHERE team_id = $1`, store.DefaultTeamID); n != 1 {
			t.Fatalf("installation.team_id rows = %d", n)
		}
		// Once an account exists, setup is done, whatever the token.
		for _, tok := range []string{token, "", "anything"} {
			_, err = f.svc.Setup(ctx, identity.SetupInput{
				Email: "other@example.com", DisplayName: "Other", Password: adminPW, SetupToken: tok, TeamName: "Default team",
			})
			assertIs(t, err, identity.ErrSetupDone)
		}

		if _, err := f.svc.Login(ctx, "admin@example.com", adminPW); err != nil {
			t.Fatalf("Login after setup: %v", err)
		}
	})
}

func TestSetupConcurrentOnlyOneWins(t *testing.T) {
	t.Parallel()
	eachEngineFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		token := f.setupToken(t)

		const n = 6
		var (
			wg    sync.WaitGroup
			start = make(chan struct{})
			errs  = make([]error, n)
		)
		for i := range n {
			wg.Go(func() {
				<-start
				_, errs[i] = f.svc.Setup(ctx, identity.SetupInput{
					Email:       fmt.Sprintf("admin%d@example.com", i),
					DisplayName: "Admin", Password: adminPW, SetupToken: token, TeamName: "Default team",
				})
			})
		}
		close(start)
		wg.Wait()

		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			// A loser sees either the account or the used-up token.
			case errors.Is(err, identity.ErrSetupDone), errors.Is(err, identity.ErrSetupToken):
			default:
				t.Errorf("unexpected Setup error: %v", err)
			}
		}
		if ok != 1 {
			t.Fatalf("successful setups = %d, want 1 (errs %v)", ok, errs)
		}
		if n := f.count(t, `SELECT count(*) FROM users`); n != 1 {
			t.Fatalf("users = %d, want 1", n)
		}
		if n := f.count(t, `SELECT count(*) FROM setup_token`); n != 0 {
			t.Fatalf("setup_token rows = %d, want 0", n)
		}
	})
}

// setupTokenValid is SetupTokenValid failing the test on error.
func (f fixture) setupTokenValid(t *testing.T, token string) bool {
	t.Helper()
	ok, err := f.svc.SetupTokenValid(context.Background(), token)
	if err != nil {
		t.Fatalf("SetupTokenValid: %v", err)
	}
	return ok
}

func TestSetupToken(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		in := identity.SetupInput{Email: adminEmail, DisplayName: "Admin", Password: adminPW, TeamName: "Default team"}

		// Before any token is issued nothing is accepted, not even "".
		for _, tok := range []string{"", "anything"} {
			if f.setupTokenValid(t, tok) {
				t.Errorf("no token issued: SetupTokenValid(%q) = true", tok)
			}
			in.SetupToken = tok
			_, err := f.svc.Setup(ctx, in)
			assertIs(t, err, identity.ErrSetupToken)
		}

		token := f.setupToken(t)
		for _, tok := range []string{"", "wrong", token[:len(token)-1], token + " ", " " + token, token + "x", strings.ToUpper(token)} {
			if tok == token {
				continue
			}
			if f.setupTokenValid(t, tok) {
				t.Errorf("SetupTokenValid(%q) = true, want false", tok)
			}
			in.SetupToken = tok
			_, err := f.svc.Setup(ctx, in)
			assertIs(t, err, identity.ErrSetupToken)
		}
		if need, _ := f.svc.NeedsSetup(ctx); !need {
			t.Fatal("rejected setup created a user")
		}
		if !f.setupTokenValid(t, token) {
			t.Fatal("rejected setups invalidated the token")
		}

		// Setup uses the token up.
		in.SetupToken = token
		if _, err := f.svc.Setup(ctx, in); err != nil {
			t.Fatalf("Setup with token: %v", err)
		}
		if n := f.count(t, `SELECT count(*) FROM setup_token`); n != 0 {
			t.Fatalf("setup_token rows after setup = %d, want 0", n)
		}
		if f.setupTokenValid(t, token) {
			t.Error("token still valid after setup")
		}
	})
}

// EnsureSetupToken replaces the setup token on every boot, so a restart
// recovers a lost link, except that a token issued within SetupTokenReuse
// is shared (replicas starting together log one link).
func TestEnsureSetupToken(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		if identity.SetupTokenTTL != 24*time.Hour || identity.SetupTokenReuse != 5*time.Minute {
			t.Errorf("SetupTokenTTL = %v, SetupTokenReuse = %v; want 24h, 5m", identity.SetupTokenTTL, identity.SetupTokenReuse)
		}

		first, err := f.svc.EnsureSetupToken(ctx)
		if err != nil {
			t.Fatalf("EnsureSetupToken: %v", err)
		}
		if first.Token == "" || !first.ExpiresAt.Equal(f.clock.Now().Add(identity.SetupTokenTTL)) {
			t.Fatalf("first = %+v, want a token expiring in SetupTokenTTL", first)
		}
		if !f.setupTokenValid(t, first.Token) {
			t.Fatal("issued token not valid")
		}

		// Within SetupTokenReuse, later calls report it without issuing another.
		f.clock.Advance(identity.SetupTokenReuse - time.Millisecond)
		again, err := f.svc.EnsureSetupToken(ctx)
		if err != nil {
			t.Fatalf("EnsureSetupToken again: %v", err)
		}
		if again.Token != "" || !again.ExpiresAt.Equal(first.ExpiresAt) {
			t.Fatalf("again = %+v, want no token and expiry %v", again, first.ExpiresAt)
		}
		if !f.setupTokenValid(t, first.Token) {
			t.Fatal("shared token no longer valid")
		}

		// From SetupTokenReuse on, a boot replaces it: the old link stops working.
		f.clock.Advance(time.Millisecond)
		second, err := f.svc.EnsureSetupToken(ctx)
		if err != nil {
			t.Fatalf("EnsureSetupToken after reuse window: %v", err)
		}
		if second.Token == "" || second.Token == first.Token || !second.ExpiresAt.Equal(f.clock.Now().Add(identity.SetupTokenTTL)) {
			t.Fatalf("second = %+v, want a new token expiring in SetupTokenTTL", second)
		}
		if f.setupTokenValid(t, first.Token) || !f.setupTokenValid(t, second.Token) {
			t.Fatal("want only the new token valid")
		}
		if n := f.count(t, `SELECT count(*) FROM setup_token`); n != 1 {
			t.Fatalf("setup_token rows = %d, want 1", n)
		}
		_, err = f.svc.Setup(ctx, identity.SetupInput{
			Email: adminEmail, DisplayName: "Admin", Password: adminPW, SetupToken: first.Token, TeamName: "Default team",
		})
		assertIs(t, err, identity.ErrSetupToken)

		// An expired token is refused and replaced.
		f.clock.Advance(identity.SetupTokenTTL)
		if f.setupTokenValid(t, second.Token) {
			t.Fatal("token valid at its expiry")
		}
		next, err := f.svc.EnsureSetupToken(ctx)
		if err != nil {
			t.Fatalf("EnsureSetupToken after expiry: %v", err)
		}
		if next.Token == "" || next.Token == second.Token {
			t.Fatalf("next = %+v, want a new token", next)
		}
		if _, err := f.svc.Setup(ctx, identity.SetupInput{
			Email: adminEmail, DisplayName: "Admin", Password: adminPW, SetupToken: next.Token, TeamName: "Default team",
		}); err != nil {
			t.Fatalf("Setup with new token: %v", err)
		}
		_, err = f.svc.EnsureSetupToken(ctx)
		assertIs(t, err, identity.ErrSetupDone)
	})
}

// Replicas starting together issue one token between them.
func TestEnsureSetupTokenConcurrent(t *testing.T) {
	t.Parallel()
	eachEngineFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()

		const n = 6
		var (
			wg    sync.WaitGroup
			start = make(chan struct{})
			links = make([]identity.SetupLink, n)
			errs  = make([]error, n)
		)
		for i := range n {
			wg.Go(func() {
				<-start
				links[i], errs[i] = f.svc.EnsureSetupToken(ctx)
			})
		}
		close(start)
		wg.Wait()

		var issued []string
		for i, err := range errs {
			if err != nil {
				t.Fatalf("EnsureSetupToken %d: %v", i, err)
			}
			if links[i].Token != "" {
				issued = append(issued, links[i].Token)
			}
			if !links[i].ExpiresAt.Equal(links[0].ExpiresAt) {
				t.Errorf("link %d expires %v, want %v", i, links[i].ExpiresAt, links[0].ExpiresAt)
			}
		}
		if len(issued) != 1 {
			t.Fatalf("issued tokens = %d, want 1 (%+v)", len(issued), links)
		}
		if !f.setupTokenValid(t, issued[0]) {
			t.Fatal("the issued token is not valid")
		}
		if n := f.count(t, `SELECT count(*) FROM setup_token`); n != 1 {
			t.Fatalf("setup_token rows = %d, want 1", n)
		}
	})
}

func TestSetupValidation(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		valid := identity.SetupInput{Email: adminEmail, DisplayName: "Admin", Password: adminPW, SetupToken: f.setupToken(t), TeamName: "Default team"}
		cases := []struct {
			name  string
			edit  func(*identity.SetupInput)
			field string
		}{
			{"bad email", func(in *identity.SetupInput) { in.Email = "not-an-email" }, "email"},
			{"name too long", func(in *identity.SetupInput) { in.DisplayName = strings.Repeat("é", 65) }, "display_name"},
			{"short Unicode password", func(in *identity.SetupInput) { in.Password = strings.Repeat("ü", 7) }, "password"},
			{"password is email any case", func(in *identity.SetupInput) {
				in.Email = "Long.Admin@Example.com"
				in.Password = "long.admin@EXAMPLE.com"
			}, "password"},
			{"empty team name", func(in *identity.SetupInput) { in.TeamName = "  " }, "team_name"},
			{"invalid team slug", func(in *identity.SetupInput) { in.TeamSlug = "1-crew" }, "team_slug"},
			{"reserved team slug", func(in *identity.SetupInput) { in.TeamSlug = "admin" }, "team_slug"},
			{"underivable team slug", func(in *identity.SetupInput) { in.TeamName = "!!" }, "team_slug"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				in := valid
				tc.edit(&in)
				_, err := f.svc.Setup(ctx, in)
				assertValidation(t, err, tc.field)
			})
		}
		if need, _ := f.svc.NeedsSetup(ctx); !need {
			t.Fatal("invalid setup created a user")
		}
		// Boundaries are accepted.
		in := valid
		in.DisplayName = strings.Repeat("é", 64)
		in.Password = strings.Repeat("ü", 8)
		if _, err := f.svc.Setup(ctx, in); err != nil {
			t.Fatalf("Setup at limits: %v", err)
		}
	})
}

// Unknown emails must cost a real hash check from the first login on, even
// when the first such login is cancelled, or timing reveals registered emails.
func TestUnknownEmailDummyHashReady(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		if !identity.DummyHashUsable(f.svc) {
			t.Fatal("dummy hash not ready after NewService")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := f.svc.Login(ctx, "nobody@example.com", "whatever password"); err == nil {
			t.Fatal("Login with unknown email succeeded")
		}
		if !identity.DummyHashUsable(f.svc) {
			t.Fatal("dummy hash lost after a cancelled login")
		}
	})
}

// A member must never be the first account: /setup would then be gone and
// no admin could ever exist.
func TestSignupRequiresSetup(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		_, err := f.svc.Signup(ctx, identity.SignupInput{
			TeamInvite: "garbage", Google: testkit.Google("bob@example.com", "Bob"),
		})
		assertIs(t, err, identity.ErrSetupRequired)
		if need, err := f.svc.NeedsSetup(ctx); err != nil || !need {
			t.Fatalf("NeedsSetup = %v, %v; want true", need, err)
		}
		if n := f.count(t, `SELECT count(*) FROM google_identities`); n != 0 {
			t.Fatalf("google_identities = %d, want 0", n)
		}
		f.setup(t)
	})
}

func TestSignupCreatesGoogleMember(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		f.clock.Advance(time.Minute)
		token := f.invite(t, admin, "Bob@Example.com")
		f.clock.Advance(time.Minute)

		g := identity.GoogleProfile{Subject: "sub-bob", Email: "BOB@example.com", EmailVerified: true, Name: "  Bob \n  Builder "}
		u, err := f.svc.Signup(ctx, identity.SignupInput{TeamInvite: token, Google: g})
		if err != nil {
			t.Fatalf("Signup: %v", err)
		}
		if u.Role != identity.RoleMember || u.IsAdmin() {
			t.Errorf("role = %q, want member", u.Role)
		}
		if u.Email != "BOB@example.com" || u.DisplayName != "Bob Builder" {
			t.Errorf("user = %+v, want Google email as given and collapsed name", u)
		}
		if !u.EmailVerified || u.Disabled || u.ID == "" || u.ID == admin.ID || !u.CreatedAt.Equal(f.clock.Now()) {
			t.Errorf("user = %+v", u)
		}
		got, err := f.svc.User(ctx, u.ID)
		if err != nil || got != u {
			t.Fatalf("User = %+v, %v; want %+v", got, err, u)
		}

		// No password: the member cannot log in with one.
		if n := f.count(t, `SELECT count(*) FROM password_credentials WHERE user_id = $1`, u.ID); n != 0 {
			t.Errorf("password_credentials rows = %d, want 0", n)
		}
		for _, pw := range []string{"", adminPW, "correct horse battery staple"} {
			_, err = f.svc.Login(ctx, "bob@example.com", pw)
			assertIs(t, err, identity.ErrInvalidCredentials)
		}

		// The Google identity is linked by subject.
		var linked, email string
		var created, lastLogin time.Time
		if err := f.db.Read.QueryRowContext(ctx,
			`SELECT user_id, email, created_at, last_login_at FROM google_identities WHERE subject = $1`, "sub-bob").
			Scan(&linked, &email, store.ScanTime(&created), store.ScanTime(&lastLogin)); err != nil {
			t.Fatalf("read google identity: %v", err)
		}
		if linked != u.ID || email != "BOB@example.com" || !created.Equal(f.clock.Now()) || !lastLogin.Equal(created) {
			t.Errorf("google identity = %s %s %v %v", linked, email, created, lastLogin)
		}

		// The invite is used.
		if f.inviteActive(t, token) {
			t.Error("invite still active after signup")
		}
		invs, err := f.svc.InstallationInvites(ctx, admin.ID)
		if err != nil || len(invs) != 1 {
			t.Fatalf("InstallationInvites = %+v, %v", invs, err)
		}
		if invs[0].Status(f.clock.Now()) != identity.InviteUsed || !invs[0].UsedAt.Equal(f.clock.Now()) {
			t.Errorf("invite = %+v, want used now", invs[0])
		}
		_, err = f.svc.Signup(ctx, identity.SignupInput{TeamInvite: token, Google: testkit.Google("bob@example.com", "Again")})
		assertIs(t, err, identity.ErrInviteInvalid)

		signedIn, err := f.svc.GoogleSignIn(ctx, g)
		if err != nil || signedIn.ID != u.ID {
			t.Fatalf("GoogleSignIn = %+v, %v; want %s", signedIn, err, u.ID)
		}
	})
}

func TestSignupRejectsGoogleProfile(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		token := f.invite(t, admin, "bob@example.com")
		valid := testkit.Google("bob@example.com", "Bob")
		cases := []struct {
			name  string
			edit  func(*identity.GoogleProfile)
			field string
			want  error
		}{
			{"blank subject", func(g *identity.GoogleProfile) { g.Subject = " \t " }, "subject", nil},
			{"bad email", func(g *identity.GoogleProfile) { g.Email = "not-an-email" }, "email", nil},
			{"unverified email", func(g *identity.GoogleProfile) { g.EmailVerified = false }, "", identity.ErrEmailUnverified},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				g := valid
				tc.edit(&g)
				_, err := f.svc.Signup(ctx, identity.SignupInput{TeamInvite: token, Google: g})
				if tc.want != nil {
					assertIs(t, err, tc.want)
				} else {
					assertValidation(t, err, tc.field)
				}
			})
		}
		if !f.inviteActive(t, token) {
			t.Fatal("rejected profile consumed the invite")
		}
		if n := f.count(t, `SELECT count(*) FROM users`); n != 1 {
			t.Fatalf("users = %d, want only the admin", n)
		}
		if _, err := f.svc.Signup(ctx, identity.SignupInput{TeamInvite: token, Google: valid}); err != nil {
			t.Fatalf("Signup after rejections: %v", err)
		}
	})
}

func TestGoogleSignIn(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		bob := f.member(t, admin, "bob@example.com")
		carol := f.member(t, admin, "carol@example.com")
		bobG := testkit.Google("bob@example.com", "Bob")
		carolG := testkit.Google("carol@example.com", "Carol")

		// Each subject maps to its own account.
		for _, tc := range []struct {
			g    identity.GoogleProfile
			want string
		}{{bobG, bob.ID}, {carolG, carol.ID}} {
			u, err := f.svc.GoogleSignIn(ctx, tc.g)
			if err != nil || u.ID != tc.want {
				t.Fatalf("GoogleSignIn(%s) = %+v, %v; want %s", tc.g.Subject, u, err, tc.want)
			}
		}
		// The email is ignored: the subject decides.
		swapped := bobG
		swapped.Email = "carol@example.com"
		swapped.EmailVerified = false
		if u, err := f.svc.GoogleSignIn(ctx, swapped); err != nil || u.ID != bob.ID {
			t.Fatalf("GoogleSignIn with Carol's email = %+v, %v; want Bob", u, err)
		}
		// Subjects are compared as stored at signup: trimmed.
		padded := bobG
		padded.Subject = " " + bobG.Subject + " "
		if u, err := f.svc.GoogleSignIn(ctx, padded); err != nil || u.ID != bob.ID {
			t.Fatalf("GoogleSignIn with a padded subject = %+v, %v; want Bob", u, err)
		}
		sameEmail := bobG
		sameEmail.Subject = "someone-else"
		_, err := f.svc.GoogleSignIn(ctx, sameEmail)
		assertIs(t, err, identity.ErrNoAccount)
		_, err = f.svc.GoogleSignIn(ctx, testkit.Google(adminEmail, "Admin"))
		assertIs(t, err, identity.ErrNoAccount)
		for _, sub := range []string{"", "  "} {
			g := bobG
			g.Subject = sub
			_, err = f.svc.GoogleSignIn(ctx, g)
			assertValidation(t, err, "subject")
		}

		// Sign-in records the time.
		f.clock.Advance(time.Hour)
		if _, err := f.svc.GoogleSignIn(ctx, bobG); err != nil {
			t.Fatal(err)
		}
		lastLogin := func(subject string) time.Time {
			t.Helper()
			var at time.Time
			if err := f.db.Read.QueryRowContext(ctx,
				`SELECT last_login_at FROM google_identities WHERE subject = $1`, subject).Scan(store.ScanTime(&at)); err != nil {
				t.Fatal(err)
			}
			return at
		}
		if got := lastLogin(bobG.Subject); !got.Equal(f.clock.Now()) {
			t.Errorf("Bob last_login_at = %v, want %v", got, f.clock.Now())
		}
		if got := lastLogin(carolG.Subject); got.Equal(f.clock.Now()) {
			t.Error("Carol's last_login_at touched by Bob's sign-in")
		}

		// Disabled accounts cannot sign in; re-enabled ones can.
		if err := f.svc.SetDisabled(ctx, admin.ID, bob.ID, true); err != nil {
			t.Fatal(err)
		}
		_, err = f.svc.GoogleSignIn(ctx, bobG)
		assertIs(t, err, identity.ErrDisabled)
		if u, err := f.svc.GoogleSignIn(ctx, carolG); err != nil || u.ID != carol.ID {
			t.Fatalf("GoogleSignIn Carol while Bob disabled = %+v, %v", u, err)
		}
		if err := f.svc.SetDisabled(ctx, admin.ID, bob.ID, false); err != nil {
			t.Fatal(err)
		}
		if u, err := f.svc.GoogleSignIn(ctx, bobG); err != nil || u.ID != bob.ID || u.Disabled {
			t.Fatalf("GoogleSignIn after enable = %+v, %v", u, err)
		}
	})
}

func TestLogin(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)

		u, err := f.svc.Login(ctx, "  ADMIN@example.com ", adminPW)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		if u.ID != admin.ID {
			t.Fatalf("Login user = %q, want %q", u.ID, admin.ID)
		}
		_, err = f.svc.Login(ctx, adminEmail, "wrong password!")
		assertIs(t, err, identity.ErrInvalidCredentials)
		_, err = f.svc.Login(ctx, "nobody@example.com", adminPW)
		assertIs(t, err, identity.ErrInvalidCredentials)
		_, err = f.svc.Login(ctx, "", "")
		assertIs(t, err, identity.ErrInvalidCredentials)
	})
}

func TestLoginDisabled(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		// No operation disables the only admin; do it in SQL.
		setDisabled := func(at time.Time) {
			t.Helper()
			if _, err := f.db.Write.ExecContext(ctx, `UPDATE users SET disabled_at = $1 WHERE id = $2`, f.db.TimeArg(at), admin.ID); err != nil {
				t.Fatal(err)
			}
		}
		setDisabled(f.clock.Now())
		_, err := f.svc.Login(ctx, adminEmail, "wrong password!")
		assertIs(t, err, identity.ErrInvalidCredentials)
		_, err = f.svc.Login(ctx, adminEmail, adminPW)
		assertIs(t, err, identity.ErrDisabled)

		setDisabled(time.Time{}) // NULL
		if _, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login after enable: %v", err)
		}

		// A disabled member with a password gets ErrDisabled only after the
		// correct password.
		m := f.member(t, admin, "bob@example.com")
		f.copyAdminPassword(t, admin.ID, m.ID)
		if err := f.svc.SetDisabled(ctx, admin.ID, m.ID, true); err != nil {
			t.Fatalf("SetDisabled: %v", err)
		}
		_, err = f.svc.Login(ctx, "bob@example.com", "wrong password!")
		assertIs(t, err, identity.ErrInvalidCredentials)
		_, err = f.svc.Login(ctx, "bob@example.com", adminPW)
		assertIs(t, err, identity.ErrDisabled)
	})
}

// Any user with a password signs in with it, whatever the
// signup settings: turning password signup off grandfathers existing
// passwords, the admin's included.
func TestLoginWebIgnoresSettings(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m, err := f.svc.PasswordSignup(ctx, identity.PasswordSignupInput{
			Email: "bob@example.com", DisplayName: "Bob", Password: "bob password 12", TeamInvite: f.invite(t, admin, "bob@example.com"),
		})
		if err != nil {
			t.Fatalf("PasswordSignup: %v", err)
		}
		// A Google-only member has no password.
		f.member(t, admin, "gail@example.com")

		for _, v := range []identity.Settings{identity.DefaultSettings, {}} {
			f.settings(t, admin, v)
			if u, err := f.svc.Login(ctx, " Bob@Example.com", "bob password 12"); err != nil || u.ID != m.ID {
				t.Fatalf("%+v: member web Login = %+v, %v", v, u, err)
			}
			if u, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil || u.ID != admin.ID {
				t.Fatalf("%+v: admin web Login = %+v, %v", v, u, err)
			}
			_, err = f.svc.Login(ctx, "bob@example.com", "wrong password!")
			assertIs(t, err, identity.ErrInvalidCredentials)
			_, err = f.svc.Login(ctx, "gail@example.com", "")
			assertIs(t, err, identity.ErrInvalidCredentials)
			_, err = f.svc.Login(ctx, "nobody@example.com", adminPW)
			assertIs(t, err, identity.ErrInvalidCredentials)
		}
	})
}

// Limits are opt-in: by default nothing is counted or refused.
func TestRateLimitOffByDefault(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		f.setup(t)
		for range 11 {
			_, err := f.svc.Login(ctx, adminEmail, "wrong password!")
			assertIs(t, err, identity.ErrInvalidCredentials)
		}
		if _, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login: %v", err)
		}
		if n := f.count(t, `SELECT count(*) FROM login_throttle`); n != 0 {
			t.Fatalf("throttle rows = %d, want 0", n)
		}
	})
}

// One address is limited per action, IPv6 by its /64, without affecting
// other addresses.
func TestAllowClient(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{RateLimit: true}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		allow := func(action identity.ClientAction, addr string) error {
			return f.svc.AllowClient(ctx, action, netip.MustParseAddr(addr))
		}
		for i := range 60 {
			if err := allow(identity.ClientRegister, fmt.Sprintf("2001:db8::%x", i+1)); err != nil {
				t.Fatalf("request %d: %v", i+1, err)
			}
		}
		assertIs(t, allow(identity.ClientRegister, "2001:db8::ffff"), identity.ErrThrottled)
		for _, err := range []error{
			allow(identity.ClientRegister, "2001:db8:0:1::1"),
			allow(identity.ClientSignIn, "2001:db8::1"),
			allow(identity.ClientRegister, "192.0.2.1"),
		} {
			if err != nil {
				t.Fatalf("another address or action: %v", err)
			}
		}
		f.clock.Advance(15 * time.Minute)
		if err := allow(identity.ClientRegister, "2001:db8::1"); err != nil {
			t.Fatalf("after the window: %v", err)
		}
	})
}

func TestLoginThrottle(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{RateLimit: true}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		f.setup(t)

		for i := range 10 {
			_, err := f.svc.Login(ctx, adminEmail, "wrong password!")
			if !errors.Is(err, identity.ErrInvalidCredentials) {
				t.Fatalf("attempt %d: err = %v, want ErrInvalidCredentials", i+1, err)
			}
		}
		f.clock.Advance(time.Minute)
		_, err := f.svc.Login(ctx, "Admin@Example.com", adminPW)
		assertIs(t, err, identity.ErrThrottled)
		var te *identity.ThrottleError
		if !errors.As(err, &te) {
			t.Fatalf("err = %T, want *ThrottleError", err)
		}
		if te.RetryAfter != 14*time.Minute {
			t.Errorf("RetryAfter = %v, want 14m", te.RetryAfter)
		}
		// Other emails are not affected.
		_, err = f.svc.Login(ctx, "nobody@example.com", adminPW)
		assertIs(t, err, identity.ErrInvalidCredentials)

		f.clock.Advance(14*time.Minute - time.Millisecond)
		_, err = f.svc.Login(ctx, adminEmail, adminPW)
		assertIs(t, err, identity.ErrThrottled)
		f.clock.Advance(time.Millisecond)
		if _, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login after window: %v", err)
		}
	})
}

func TestLoginThrottleUnknownEmail(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{RateLimit: true}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		for range 10 {
			_, err := f.svc.Login(ctx, "ghost@example.com", "whatever password")
			assertIs(t, err, identity.ErrInvalidCredentials)
		}
		_, err := f.svc.Login(ctx, "ghost@example.com", "whatever password")
		assertIs(t, err, identity.ErrThrottled)
	})
}

func TestLoginSuccessResetsThrottle(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{RateLimit: true}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		f.setup(t)
		fail := func(n int) {
			t.Helper()
			for range n {
				_, err := f.svc.Login(ctx, adminEmail, "wrong password!")
				assertIs(t, err, identity.ErrInvalidCredentials)
			}
		}
		fail(9)
		if _, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login: %v", err)
		}
		fail(9)
		if _, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login after reset: %v", err)
		}
	})
}

// The throttle limit holds when attempts race on one key, across services
// as separate replicas would run them.
func TestLoginThrottleConcurrent(t *testing.T) {
	t.Parallel()
	eachEngineFixture(t, identity.Options{RateLimit: true}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		f.setup(t)
		for range 7 {
			_, err := f.svc.Login(ctx, adminEmail, "wrong password!")
			assertIs(t, err, identity.ErrInvalidCredentials)
		}
		const racers = 6
		var (
			wg    sync.WaitGroup
			start = make(chan struct{})
			errs  = make([]error, racers)
		)
		for i := range racers {
			svc := f.svc
			if i%2 == 1 {
				svc = f.otherLimited()
			}
			wg.Go(func() {
				<-start
				_, errs[i] = svc.Login(ctx, adminEmail, "wrong password!")
			})
		}
		close(start)
		wg.Wait()
		checked := 0
		for _, err := range errs {
			switch {
			case errors.Is(err, identity.ErrInvalidCredentials):
				checked++
			case !errors.Is(err, identity.ErrThrottled):
				t.Fatalf("Login: %v", err)
			}
		}
		if checked != 3 {
			t.Fatalf("passwords checked = %d, want the 3 left of the limit of 10 (errs %v)", checked, errs)
		}
		_, err := f.otherLimited().Login(ctx, adminEmail, adminPW)
		assertIs(t, err, identity.ErrThrottled)
	})
}

// The throttle lives in the database: a restarted process (or another
// replica) sees it, and the stored key is not the email.
func TestLoginThrottleShared(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Start: fixtureStart}, func(t *testing.T, env *testkit.Env) {
		ctx := context.Background()
		f := newFixture(t, env, identity.Options{RateLimit: true})
		f.setup(t)
		for range 10 {
			_, err := f.svc.Login(ctx, adminEmail, "wrong password!")
			assertIs(t, err, identity.ErrInvalidCredentials)
		}
		restarted := identity.NewService(env.Reopen(t), identity.Options{Now: env.Clock.Now, HashParams: testkit.CheapHash, RateLimit: true})
		_, err := restarted.Login(ctx, adminEmail, adminPW)
		assertIs(t, err, identity.ErrThrottled)
		if n := f.count(t, `SELECT count(*) FROM login_throttle WHERE key LIKE '%example.com%'`); n != 0 {
			t.Fatalf("throttle rows keyed by email = %d, want 0", n)
		}
		env.Clock.Advance(15 * time.Minute)
		if _, err := restarted.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login after window: %v", err)
		}
		// Success clears the key; nothing is left for the email.
		if n := f.count(t, `SELECT count(*) FROM login_throttle`); n != 0 {
			t.Fatalf("throttle rows after success = %d, want 0", n)
		}
	})
}

// Starting a window prunes expired keys, so the table does not grow with
// every email ever tried.
func TestLoginThrottlePrunesExpired(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{RateLimit: true}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		for i := range 3 {
			_, err := f.svc.Login(ctx, fmt.Sprintf("ghost%d@example.com", i), "whatever password")
			assertIs(t, err, identity.ErrInvalidCredentials)
		}
		f.clock.Advance(15 * time.Minute)
		_, err := f.svc.Login(ctx, "another@example.com", "whatever password")
		assertIs(t, err, identity.ErrInvalidCredentials)
		if n := f.count(t, `SELECT count(*) FROM login_throttle`); n != 1 {
			t.Fatalf("throttle rows = %d, want 1 (expired keys pruned)", n)
		}
	})
}

// Wrong current passwords are throttled per user like logins.
func TestChangePasswordThrottle(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{RateLimit: true}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		for range 10 {
			err := f.svc.ChangePassword(ctx, admin.ID, "wrong password!", "brand new password", "")
			assertValidation(t, err, "current_password")
		}
		err := f.svc.ChangePassword(ctx, admin.ID, adminPW, "brand new password", "")
		assertIs(t, err, identity.ErrThrottled)
		// Sign-in is a separate key.
		if _, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login: %v", err)
		}
	})
}

func TestLoginRehash(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		before := f.storedHash(t, admin.ID)
		if !strings.Contains(before, "$m=64,t=1,p=1$") {
			t.Fatalf("hash = %q, want cheap params", before)
		}

		other := identity.NewService(f.db, identity.Options{
			Now: f.clock.Now, HashParams: identity.HashParams{Memory: 128, Time: 2, Threads: 1},
		})
		if _, err := other.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login with new params: %v", err)
		}
		after := f.storedHash(t, admin.ID)
		if after == before || !strings.Contains(after, "$m=128,t=2,p=1$") {
			t.Fatalf("hash after login = %q, want rehashed with new params", after)
		}
		if _, err := other.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("Login after rehash: %v", err)
		}
		if got := f.storedHash(t, admin.ID); got != after {
			t.Errorf("hash changed again without param change")
		}
		_, err := other.Login(ctx, adminEmail, "wrong password!")
		assertIs(t, err, identity.ErrInvalidCredentials)
	})
}

func TestSessionSliding(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		start := f.clock.Now()
		s := f.session(t, admin.ID)
		if s.Token == "" || !s.ExpiresAt.Equal(start.Add(identity.SessionIdle)) {
			t.Fatalf("session = %+v", s)
		}
		assertAuthenticated(t, f, s.Token, admin.ID)

		f.clock.Advance(59 * time.Minute)
		assertAuthenticated(t, f, s.Token, admin.ID)
		if got := f.lastSeen(t, s.Token); !got.Equal(start) {
			t.Fatalf("last_seen_at = %v within 1h, want unchanged %v", got, start)
		}

		f.clock.Advance(2 * time.Minute)
		assertAuthenticated(t, f, s.Token, admin.ID)
		if got := f.lastSeen(t, s.Token); !got.Equal(f.clock.Now()) {
			t.Fatalf("last_seen_at = %v after 1h, want %v", got, f.clock.Now())
		}

		_, err := f.svc.Authenticate(ctx, "")
		assertIs(t, err, identity.ErrNotFound)
		_, err = f.svc.Authenticate(ctx, "not-a-token")
		assertIs(t, err, identity.ErrNotFound)
	})
}

func TestSessionIdleExpiry(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		admin := f.setup(t)
		used := f.session(t, admin.ID)
		idle := f.session(t, admin.ID)

		f.clock.Advance(identity.SessionIdle - time.Minute)
		assertAuthenticated(t, f, used.Token, admin.ID)

		f.clock.Advance(time.Minute)
		assertAnonymous(t, f, idle.Token)
		// The slide above keeps the used session alive.
		assertAuthenticated(t, f, used.Token, admin.ID)
	})
}

func TestSessionAbsoluteExpiry(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		admin := f.setup(t)
		s := f.session(t, admin.ID)
		for elapsed := 20 * 24 * time.Hour; elapsed < identity.SessionAbsolute; elapsed += 20 * 24 * time.Hour {
			f.clock.Advance(20 * 24 * time.Hour)
			assertAuthenticated(t, f, s.Token, admin.ID)
		}
		// 80 days so far; keep using it up to the cap.
		f.clock.Advance(10*24*time.Hour - time.Hour)
		assertAuthenticated(t, f, s.Token, admin.ID)
		f.clock.Advance(time.Hour)
		assertAnonymous(t, f, s.Token)
	})
}

func TestEndSession(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		s := f.session(t, admin.ID)
		other := f.session(t, admin.ID)
		if err := f.svc.EndSession(ctx, s.Token); err != nil {
			t.Fatalf("EndSession: %v", err)
		}
		assertAnonymous(t, f, s.Token)
		assertAuthenticated(t, f, other.Token, admin.ID)
		if err := f.svc.EndSession(ctx, s.Token); err != nil {
			t.Fatalf("EndSession again: %v", err)
		}
		if err := f.svc.EndSession(ctx, ""); err != nil {
			t.Fatalf("EndSession empty: %v", err)
		}
	})
}

func TestStartSessionErrors(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")
		if err := f.svc.SetDisabled(ctx, admin.ID, m.ID, true); err != nil {
			t.Fatal(err)
		}
		_, err := f.svc.StartSession(ctx, m.ID, "ua")
		assertIs(t, err, identity.ErrDisabled)
		_, err = f.svc.StartSession(ctx, "nope", "ua")
		assertIs(t, err, identity.ErrNotFound)
		// Overlong user agents are truncated, not rejected.
		if _, err := f.svc.StartSession(ctx, admin.ID, strings.Repeat("é", 300)); err != nil {
			t.Fatalf("StartSession long UA: %v", err)
		}
	})
}

func TestChangePassword(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")
		keep := f.session(t, admin.ID)
		other := f.session(t, admin.ID)
		memberSession := f.session(t, m.ID)
		const next = "eight-pw"

		err := f.svc.ChangePassword(ctx, admin.ID, "wrong password!", next, keep.Token)
		assertValidation(t, err, "current_password")
		err = f.svc.ChangePassword(ctx, admin.ID, adminPW, "short", keep.Token)
		assertValidation(t, err, "new_password")
		err = f.svc.ChangePassword(ctx, admin.ID, adminPW, "ADMIN@example.com", keep.Token)
		assertValidation(t, err, "new_password")
		assertAuthenticated(t, f, other.Token, admin.ID)

		if err := f.svc.ChangePassword(ctx, admin.ID, adminPW, next, keep.Token); err != nil {
			t.Fatalf("ChangePassword: %v", err)
		}
		assertAuthenticated(t, f, keep.Token, admin.ID)
		assertAnonymous(t, f, other.Token)
		assertAuthenticated(t, f, memberSession.Token, m.ID)

		_, err = f.svc.Login(ctx, adminEmail, adminPW)
		assertIs(t, err, identity.ErrInvalidCredentials)
		if _, err := f.svc.Login(ctx, adminEmail, next); err != nil {
			t.Fatalf("Login with new password: %v", err)
		}
	})
}

// Only a user with a password can change it, whatever their role.
func TestChangePasswordNeedsPassword(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")
		s := f.session(t, m.ID)
		other := f.session(t, m.ID)

		err := f.svc.ChangePassword(ctx, m.ID, "", "brand new password", s.Token)
		assertIs(t, err, identity.ErrForbidden)
		assertAuthenticated(t, f, other.Token, m.ID)
		_, err = f.svc.Login(ctx, "bob@example.com", "brand new password")
		assertIs(t, err, identity.ErrInvalidCredentials)

		// A member with a password changes it like an admin.
		f.copyAdminPassword(t, admin.ID, m.ID)
		err = f.svc.ChangePassword(ctx, m.ID, "wrong password!", "brand new password", s.Token)
		assertValidation(t, err, "current_password")
		if err := f.svc.ChangePassword(ctx, m.ID, adminPW, "brand new password", s.Token); err != nil {
			t.Fatalf("member ChangePassword: %v", err)
		}
		assertAuthenticated(t, f, s.Token, m.ID)
		assertAnonymous(t, f, other.Token)
		if u, err := f.svc.Login(ctx, "bob@example.com", "brand new password"); err != nil || u.ID != m.ID {
			t.Fatalf("Login with new password = %+v, %v", u, err)
		}
		if _, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("admin password changed: %v", err)
		}

		err = f.svc.ChangePassword(ctx, "nope", adminPW, "brand new password", "")
		assertIs(t, err, identity.ErrNotFound)
	})
}

func TestAdminOpsForbidMembers(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")
		inv, _, err := f.svc.InviteToTeam(ctx, admin.ID, store.DefaultTeamID, "carol@example.com", identity.TeamMember)
		if err != nil {
			t.Fatal(err)
		}
		for _, actor := range []string{m.ID, "unknown-actor", ""} {
			ops := map[string]func() error{
				"Users": func() error { _, err := f.svc.Users(ctx, actor); return err },
				"SetDisabled": func() error {
					return f.svc.SetDisabled(ctx, actor, admin.ID, true)
				},
				"InstallationInvites":   func() error { _, err := f.svc.InstallationInvites(ctx, actor); return err },
				"AdminRevokeTeamInvite": func() error { return f.svc.AdminRevokeTeamInvite(ctx, actor, inv.ID) },
				"UpdateSettings": func() error {
					return f.svc.UpdateSettings(ctx, actor, identity.Settings{})
				},
			}
			for name, op := range ops {
				if err := op(); !errors.Is(err, identity.ErrForbidden) {
					t.Errorf("%s by %q: err = %v, want ErrForbidden", name, actor, err)
				}
			}
		}
		// Nothing changed.
		if _, err := f.svc.Login(ctx, adminEmail, adminPW); err != nil {
			t.Fatalf("admin login: %v", err)
		}
		invs, err := f.svc.InstallationInvites(ctx, admin.ID)
		if err != nil || len(invs) != 2 {
			t.Fatalf("InstallationInvites = %+v, %v", invs, err)
		}
		for _, i := range invs {
			if i.ID == inv.ID && i.Status(f.clock.Now()) != identity.InviteActive {
				t.Errorf("invite %s status = %s, want active", i.ID, i.Status(f.clock.Now()))
			}
		}
		if got, err := f.svc.Settings(ctx); err != nil || got != identity.DefaultSettings {
			t.Fatalf("Settings = %+v, %v; want unchanged defaults", got, err)
		}
	})
}

func TestSetDisabled(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")

		err := f.svc.SetDisabled(ctx, admin.ID, admin.ID, true)
		assertValidation(t, err, "user")
		err = f.svc.SetDisabled(ctx, admin.ID, "nope", true)
		assertIs(t, err, identity.ErrNotFound)

		s1 := f.session(t, m.ID)
		s2 := f.session(t, m.ID)
		adminSession := f.session(t, admin.ID)
		if err := f.svc.SetDisabled(ctx, admin.ID, m.ID, true); err != nil {
			t.Fatalf("SetDisabled: %v", err)
		}
		assertAnonymous(t, f, s1.Token)
		assertAnonymous(t, f, s2.Token)
		assertAuthenticated(t, f, adminSession.Token, admin.ID)
		got, err := f.svc.User(ctx, m.ID)
		if err != nil || !got.Disabled {
			t.Fatalf("User = %+v, %v; want disabled", got, err)
		}

		if err := f.svc.SetDisabled(ctx, admin.ID, m.ID, false); err != nil {
			t.Fatalf("enable: %v", err)
		}
		u, err := f.svc.GoogleSignIn(ctx, testkit.Google("bob@example.com", "Bob"))
		if err != nil || u.ID != m.ID || u.Disabled {
			t.Fatalf("GoogleSignIn after enable = %+v, %v", u, err)
		}
		s := f.session(t, m.ID)
		assertAuthenticated(t, f, s.Token, m.ID)
	})
}

// PasswordResetLink is an admin op: a one-time set-password link for any
// other enabled user. The newest link revokes earlier ones; using it sets
// the password and ends the user's sessions.
func TestPasswordResetLink(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		const next = "reset-pw"

		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com") // Google only: no password yet
		other := f.member(t, admin, "carol@example.com")

		// Guards: a member actor, the actor's own account, an unknown or a
		// disabled user.
		_, _, _, err := f.svc.PasswordResetLink(ctx, m.ID, other.ID)
		assertIs(t, err, identity.ErrForbidden)
		_, _, _, err = f.svc.PasswordResetLink(ctx, admin.ID, admin.ID)
		assertValidation(t, err, "user")
		_, _, _, err = f.svc.PasswordResetLink(ctx, admin.ID, "nope")
		assertIs(t, err, identity.ErrNotFound)
		if err := f.svc.SetDisabled(ctx, admin.ID, other.ID, true); err != nil {
			t.Fatal(err)
		}
		_, _, _, err = f.svc.PasswordResetLink(ctx, admin.ID, other.ID)
		assertIs(t, err, identity.ErrDisabled)
		if n := f.count(t, `SELECT count(*) FROM invites WHERE kind = 'set_password'`); n != 0 {
			t.Fatalf("links after refusals = %d, want 0", n)
		}

		_, first, _, err := f.svc.PasswordResetLink(ctx, admin.ID, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		inv, second, target, err := f.svc.PasswordResetLink(ctx, admin.ID, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if target.ID != m.ID || target.Email != m.Email {
			t.Errorf("target = %+v, want %s", target, m.ID)
		}
		if inv.Kind != identity.InviteSetPassword || inv.UserID != m.ID || inv.CreatedBy != admin.ID ||
			inv.Email != "" || !inv.ExpiresAt.Equal(f.clock.Now().Add(identity.PasswordLinkTTL)) {
			t.Errorf("link = %+v", inv)
		}
		if first == second {
			t.Fatal("links share a token")
		}
		// The second link revoked the first.
		_, err = f.svc.PasswordLink(ctx, first)
		assertIs(t, err, identity.ErrInviteInvalid)
		_, err = f.svc.SetPasswordWithLink(ctx, first, next)
		assertIs(t, err, identity.ErrInviteInvalid)
		if n := f.count(t, `SELECT count(*) FROM invites WHERE kind = 'set_password' AND revoked_at IS NOT NULL`); n != 1 {
			t.Errorf("revoked links = %d, want 1", n)
		}

		u, err := f.svc.PasswordLink(ctx, second)
		if err != nil || u.ID != m.ID {
			t.Fatalf("PasswordLink = %+v, %v", u, err)
		}
		// A signup invite token is not a password link.
		signupToken := f.invite(t, admin, "dan@example.com")
		_, err = f.svc.PasswordLink(ctx, signupToken)
		assertIs(t, err, identity.ErrInviteInvalid)
		_, err = f.svc.SetPasswordWithLink(ctx, signupToken, next)
		assertIs(t, err, identity.ErrInviteInvalid)
		if !f.inviteActive(t, signupToken) {
			t.Fatal("signup invite used as a password link")
		}

		s := f.session(t, m.ID)
		adminSession := f.session(t, admin.ID)
		_, err = f.svc.SetPasswordWithLink(ctx, second, "short")
		assertValidation(t, err, "password")
		_, err = f.svc.SetPasswordWithLink(ctx, second, "BOB@example.com")
		assertValidation(t, err, "password")
		assertAuthenticated(t, f, s.Token, m.ID)

		// The Google-only member gains a password, signs in with it, and their
		// sessions end; the admin's do not.
		_, err = f.svc.Login(ctx, m.Email, next)
		assertIs(t, err, identity.ErrInvalidCredentials)
		u, err = f.svc.SetPasswordWithLink(ctx, second, next)
		if err != nil || u.ID != m.ID {
			t.Fatalf("SetPasswordWithLink = %+v, %v", u, err)
		}
		assertAnonymous(t, f, s.Token)
		assertAuthenticated(t, f, adminSession.Token, admin.ID)
		if u, err := f.svc.Login(ctx, m.Email, next); err != nil || u.ID != m.ID {
			t.Fatalf("Login with new password = %+v, %v", u, err)
		}
		_, err = f.svc.SetPasswordWithLink(ctx, second, "another password 1")
		assertIs(t, err, identity.ErrInviteInvalid)

		// Another admin's password can be reset too.
		f.promote(t, admin, other.ID)
		if err := f.svc.SetDisabled(ctx, admin.ID, other.ID, false); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := f.svc.PasswordResetLink(ctx, admin.ID, other.ID); err != nil {
			t.Fatalf("link for another admin: %v", err)
		}

		// A link ends when its maker stops being an admin.
		_, orphan, _, err := f.svc.PasswordResetLink(ctx, other.ID, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.svc.SetRole(ctx, admin.ID, other.ID, identity.RoleMember); err != nil {
			t.Fatal(err)
		}
		_, err = f.svc.SetPasswordWithLink(ctx, orphan, "another password 1")
		assertIs(t, err, identity.ErrInviteInvalid)

		_, expiring, _, err := f.svc.PasswordResetLink(ctx, admin.ID, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.clock.Advance(identity.PasswordLinkTTL - time.Millisecond)
		if _, err := f.svc.PasswordLink(ctx, expiring); err != nil {
			t.Fatalf("PasswordLink before expiry: %v", err)
		}
		f.clock.Advance(time.Millisecond)
		_, err = f.svc.PasswordLink(ctx, expiring)
		assertIs(t, err, identity.ErrInviteInvalid)
		_, err = f.svc.SetPasswordWithLink(ctx, expiring, "another password 1")
		assertIs(t, err, identity.ErrInviteInvalid)
	})
}

// promote makes userID an admin through SetRole by actor.
func (f fixture) promote(t *testing.T, actor identity.User, userID string) {
	t.Helper()
	if err := f.svc.SetRole(context.Background(), actor.ID, userID, identity.RoleAdmin); err != nil {
		t.Fatalf("SetRole admin: %v", err)
	}
}

func (f fixture) appSession(t *testing.T, userID string) identity.Session {
	t.Helper()
	s, err := f.svc.StartSession(context.Background(), userID, "test-agent")
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	return s
}

func assertAppSession(t *testing.T, f fixture, token, wantID string) {
	t.Helper()
	u, err := f.svc.Authenticate(context.Background(), token)
	if err != nil || u.ID != wantID {
		t.Fatalf("Authenticate = %+v, %v; want %s", u, err, wantID)
	}
}

// A role change never ends sessions: a demoted admin keeps signing in as a
// member, and a promoted member's existing session carries the new role.
// The admin area checks the role on every request.
func TestRoleChangeKeepsSessions(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")
		s := f.appSession(t, m.ID)

		f.promote(t, admin, m.ID)
		if u, err := f.svc.Authenticate(ctx, s.Token); err != nil || !u.IsAdmin() {
			t.Fatalf("after promotion: %+v, %v; want admin", u, err)
		}
		if err := f.svc.SetRole(ctx, admin.ID, m.ID, identity.RoleMember); err != nil {
			t.Fatalf("SetRole member: %v", err)
		}
		u, err := f.svc.Authenticate(ctx, s.Token)
		if err != nil || u.ID != m.ID || u.IsAdmin() {
			t.Fatalf("after demotion: %+v, %v; want member session", u, err)
		}
		if n := f.count(t, `SELECT count(*) FROM sessions WHERE user_id = $1`, m.ID); n != 1 {
			t.Errorf("sessions after demotion = %d, want 1", n)
		}
		// Members start sessions as before.
		assertAppSession(t, f, f.appSession(t, m.ID).Token, m.ID)
	})
}

func TestPasswordSignupPolicy(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		in := identity.PasswordSignupInput{Email: "bob@example.com", DisplayName: "Bob", Password: "eight-pw", TeamInvite: "garbage"}

		// Never before setup.
		_, err := f.svc.PasswordSignup(ctx, in)
		assertIs(t, err, identity.ErrSetupRequired)
		if n := f.count(t, `SELECT count(*) FROM users`); n != 0 {
			t.Fatalf("users before setup = %d, want 0", n)
		}
		admin := f.setup(t)

		// An invitation is always required.
		in.TeamInvite = ""
		_, err = f.svc.PasswordSignup(ctx, in)
		assertIs(t, err, identity.ErrInviteRequired)

		// Password signup off: refused; the invitation stays usable.
		in.TeamInvite = f.invite(t, admin, "bob@example.com")
		f.settings(t, admin, identity.Settings{})
		_, err = f.svc.PasswordSignup(ctx, in)
		assertIs(t, err, identity.ErrPasswordSignupDisabled)
		if !f.inviteActive(t, in.TeamInvite) {
			t.Error("invitation used by a refused signup")
		}
		if n := f.count(t, `SELECT count(*) FROM users`); n != 1 {
			t.Fatalf("users after refused signups = %d, want only the admin", n)
		}

		f.settings(t, admin, identity.DefaultSettings)
		u, err := f.svc.PasswordSignup(ctx, in)
		if err != nil {
			t.Fatalf("PasswordSignup: %v", err)
		}
		if u.Role != identity.RoleMember || u.EmailVerified || u.Email != "bob@example.com" || u.DisplayName != "Bob" || u.Disabled {
			t.Errorf("user = %+v", u)
		}
		if got, err := f.svc.Login(ctx, "bob@example.com", in.Password); err != nil || got.ID != u.ID {
			t.Errorf("Login = %+v, %v", got, err)
		}
		_, err = f.svc.PasswordSignup(ctx, identity.PasswordSignupInput{
			Email: "carol@example.com", DisplayName: "Carol", Password: "short", TeamInvite: f.invite(t, admin, "carol@example.com"),
		})
		assertValidation(t, err, "password")
	})
}

// Signups re-read the settings in their transaction, so a replica whose
// snapshot still allows a password signup refuses it once the database does
// not.
func TestSignupSettingsStaleSnapshot(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		f.settings(t, admin, identity.DefaultSettings)
		token := f.invite(t, admin, "inv@example.com")
		other := f.otherService()
		if err := other.UpdateSettings(ctx, admin.ID, identity.Settings{}); err != nil {
			t.Fatal(err)
		}
		if got := f.svc.CurrentSettings(); got != identity.DefaultSettings {
			t.Fatalf("snapshot = %+v, want the stale defaults", got)
		}
		_, err := f.svc.PasswordSignup(ctx, identity.PasswordSignupInput{
			Email: "inv@example.com", DisplayName: "Someone", Password: "some password 12", TeamInvite: token,
		})
		assertIs(t, err, identity.ErrPasswordSignupDisabled)
		if !f.inviteActive(t, token) {
			t.Error("refused signup used the invitation")
		}
		// Google signup is unaffected.
		f.member(t, admin, "g@example.com")
		if n := f.count(t, `SELECT count(*) FROM password_credentials`); n != 1 {
			t.Errorf("password rows = %d, want only the admin's", n)
		}
	})
}

// Turning password signup off races signups on a replica whose snapshot
// still allows them: a signup either commits whole before the change or is
// refused, and none that starts after the change returns succeeds.
func TestPasswordSignupRacesSettings(t *testing.T) {
	t.Parallel()
	eachEngineFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		web := f.otherService() // snapshot stays at DefaultSettings

		const rounds, signups = 5, 3
		for round := range rounds {
			f.settings(t, admin, identity.DefaultSettings)
			before := f.count(t, `SELECT count(*) FROM users`)
			var (
				wg     sync.WaitGroup
				start  = make(chan struct{})
				off    = make(chan struct{})
				emails = make([]string, signups)
				errs   = make([]error, signups)
				late   = make([]bool, signups)
				offErr error
			)
			wg.Go(func() {
				<-start
				offErr = f.svc.UpdateSettings(ctx, admin.ID, identity.Settings{})
				close(off)
			})
			tokens := make([]string, signups)
			for i := range signups {
				emails[i] = fmt.Sprintf("r%d-%d@example.com", round, i)
				tokens[i] = f.invite(t, admin, emails[i])
			}
			lateEmail := fmt.Sprintf("after%d@example.com", round)
			lateToken := f.invite(t, admin, lateEmail)
			for i := range signups {
				wg.Go(func() {
					<-start
					select {
					case <-off:
						late[i] = true
					default:
					}
					_, errs[i] = web.PasswordSignup(ctx, identity.PasswordSignupInput{
						Email: emails[i], DisplayName: "Racer", Password: "racer password 1", TeamInvite: tokens[i],
					})
				})
			}
			close(start)
			wg.Wait()
			if offErr != nil {
				t.Fatalf("round %d: UpdateSettings: %v", round, offErr)
			}

			ok := 0
			for i, err := range errs {
				exists := f.count(t, `SELECT count(*) FROM users WHERE email_normalized = $1`, emails[i]) == 1
				switch {
				case err == nil:
					ok++
					if late[i] {
						t.Errorf("round %d: signup %d started after the change returned and succeeded", round, i)
					}
					if !exists {
						t.Errorf("round %d: successful signup %d left no user", round, i)
					}
				case errors.Is(err, identity.ErrPasswordSignupDisabled):
					if exists {
						t.Errorf("round %d: refused signup %d created a user", round, i)
					}
				default:
					t.Fatalf("round %d: signup %d: %v", round, i, err)
				}
			}
			if n := f.count(t, `SELECT count(*) FROM users`); n != before+ok {
				t.Fatalf("round %d: users = %d, want %d + %d successful signups", round, n, before, ok)
			}
			// After the change, every signup is refused, whatever the snapshot.
			_, err := web.PasswordSignup(ctx, identity.PasswordSignupInput{
				Email: lateEmail, DisplayName: "After", Password: "after password 1", TeamInvite: lateToken,
			})
			assertIs(t, err, identity.ErrPasswordSignupDisabled)
		}
	})
}

func TestSetRole(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")
		other := f.member(t, admin, "carol@example.com")

		assertValidation(t, f.svc.SetRole(ctx, admin.ID, admin.ID, identity.RoleMember), "user")
		assertValidation(t, f.svc.SetRole(ctx, admin.ID, m.ID, "owner"), "role")
		assertIs(t, f.svc.SetRole(ctx, admin.ID, "nope", identity.RoleAdmin), identity.ErrNotFound)
		assertIs(t, f.svc.SetRole(ctx, m.ID, other.ID, identity.RoleAdmin), identity.ErrForbidden)
		assertIs(t, f.svc.SetRole(ctx, "nope", m.ID, identity.RoleAdmin), identity.ErrForbidden)

		// Setting the current role changes nothing.
		if err := f.svc.SetRole(ctx, admin.ID, m.ID, identity.RoleMember); err != nil {
			t.Fatalf("SetRole same: %v", err)
		}
		f.promote(t, admin, m.ID)
		if got, _ := f.svc.User(ctx, m.ID); got.Role != identity.RoleAdmin {
			t.Fatalf("role = %s, want admin", got.Role)
		}
		// The new admin administers, including demoting the one who promoted them.
		if err := f.svc.SetRole(ctx, m.ID, admin.ID, identity.RoleMember); err != nil {
			t.Fatalf("SetRole by new admin: %v", err)
		}
		assertIs(t, f.svc.SetRole(ctx, admin.ID, m.ID, identity.RoleMember), identity.ErrForbidden)
		// The only admin left cannot demote themselves.
		assertValidation(t, f.svc.SetRole(ctx, m.ID, m.ID, identity.RoleMember), "user")
		if n := f.count(t, `SELECT count(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL`); n != 1 {
			t.Errorf("enabled admins = %d, want 1", n)
		}
	})
}

// The guard SetRole and SetDisabled share: admin can only be taken away
// from a user while another enabled admin remains.
func TestLastEnabledAdminGuard(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")

		err := identity.RequireOtherAdmin(ctx, f.svc, admin.ID)
		assertValidation(t, err, "user")
		var ve *identity.ValidationError
		if errors.As(err, &ve) && ve.Message != "at least one enabled admin must remain" {
			t.Errorf("message = %q", ve.Message)
		}
		f.promote(t, admin, m.ID)
		if err := identity.RequireOtherAdmin(ctx, f.svc, admin.ID); err != nil {
			t.Errorf("guard with another admin: %v", err)
		}
		// A disabled admin does not count.
		if err := f.svc.SetDisabled(ctx, admin.ID, m.ID, true); err != nil {
			t.Fatalf("SetDisabled admin: %v", err)
		}
		assertValidation(t, identity.RequireOtherAdmin(ctx, f.svc, admin.ID), "user")
		// The disabled admin cannot act; the enabled one cannot disable or
		// demote themselves.
		assertIs(t, f.svc.SetDisabled(ctx, m.ID, admin.ID, true), identity.ErrForbidden)
		assertIs(t, f.svc.SetRole(ctx, m.ID, admin.ID, identity.RoleMember), identity.ErrForbidden)
		assertValidation(t, f.svc.SetDisabled(ctx, admin.ID, admin.ID, true), "user")
		// Demoting a disabled admin needs no other admin.
		if err := f.svc.SetRole(ctx, admin.ID, m.ID, identity.RoleMember); err != nil {
			t.Fatalf("demote disabled admin: %v", err)
		}
	})
}

// Two admins demoting (or disabling) each other at once: serialized write
// transactions (Postgres SERIALIZABLE, SQLite's single writer) let exactly
// one through, so an enabled admin always remains.
func TestAdminsRemoveEachOtherConcurrently(t *testing.T) {
	t.Parallel()
	ops := map[string]func(s *identity.Service, actor, target string) error{
		"demote": func(s *identity.Service, actor, target string) error {
			return s.SetRole(context.Background(), actor, target, identity.RoleMember)
		},
		"disable": func(s *identity.Service, actor, target string) error {
			return s.SetDisabled(context.Background(), actor, target, true)
		},
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for round := range 5 {
				eachEngineFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
					a := f.setup(t)
					b := f.member(t, a, fmt.Sprintf("b%d@example.com", round))
					f.promote(t, a, b.ID)

					start := make(chan struct{})
					errs := make([]error, 2)
					var wg sync.WaitGroup
					for i, pair := range [][2]string{{a.ID, b.ID}, {b.ID, a.ID}} {
						wg.Go(func() {
							<-start
							errs[i] = op(f.svc, pair[0], pair[1])
						})
					}
					close(start)
					wg.Wait()

					ok := 0
					for _, err := range errs {
						if err == nil {
							ok++
							continue
						}
						var ve *identity.ValidationError
						if !errors.Is(err, identity.ErrForbidden) && !errors.As(err, &ve) {
							t.Fatalf("round %d: unexpected error %v", round, err)
						}
					}
					if ok != 1 {
						t.Fatalf("round %d: %d succeeded (%v), want exactly 1", round, ok, errs)
					}
					if n := f.count(t, `SELECT count(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL`); n != 1 {
						t.Fatalf("round %d: enabled admins = %d, want 1", round, n)
					}
				})
			}
		})
	}
}

func TestStats(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m1 := f.member(t, admin, "m1@example.com")
		m2 := f.member(t, admin, "m2@example.com")
		f.appSession(t, m1.ID)
		f.invite(t, admin, "expires@example.com")

		f.clock.Advance(8 * 24 * time.Hour)
		m3 := f.member(t, admin, "m3@example.com")
		f.promote(t, admin, m3.ID)
		if err := f.svc.SetDisabled(ctx, admin.ID, m1.ID, true); err != nil {
			t.Fatal(err)
		}
		f.appSession(t, admin.ID)
		f.appSession(t, admin.ID)
		f.appSession(t, m2.ID)
		f.appSession(t, m2.ID)
		f.invite(t, admin, "active@example.com")
		inv, _, err := f.svc.InviteToTeam(ctx, admin.ID, store.DefaultTeamID, "revoked@example.com", identity.TeamMember)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.svc.AdminRevokeTeamInvite(ctx, admin.ID, inv.ID); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := f.svc.PasswordResetLink(ctx, admin.ID, m2.ID); err != nil {
			t.Fatal(err)
		}

		got, err := f.svc.Stats(ctx, admin.ID)
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		want := identity.UserStats{Members: 2, Admins: 2, Disabled: 1, Active7d: 2, ActiveInvites: 1}
		if got != want {
			t.Errorf("Stats = %+v, want %+v", got, want)
		}

		// Activity ages out after 7 days.
		f.clock.Advance(7*24*time.Hour + time.Second)
		if got, err := f.svc.Stats(ctx, admin.ID); err != nil || got.Active7d != 0 {
			t.Errorf("Stats after a quiet week = %+v, %v; want Active7d 0", got, err)
		}

		_, err = f.svc.Stats(ctx, m2.ID)
		assertIs(t, err, identity.ErrForbidden)
		_, err = f.svc.Stats(ctx, "")
		assertIs(t, err, identity.ErrForbidden)
	})
}
