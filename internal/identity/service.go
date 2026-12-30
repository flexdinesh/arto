package identity

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"fmt"
	"net/mail"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/store"
)

const (
	// SessionIdle is how long a session lives without use.
	SessionIdle = 30 * 24 * time.Hour
	// SessionAbsolute caps a session's lifetime regardless of use.
	SessionAbsolute = 90 * 24 * time.Hour
	// sessionSlide is the minimum age of last_seen_at before Authenticate
	// extends a session, so busy sessions do not write on every request.
	sessionSlide = time.Hour

	InviteTTL       = 48 * time.Hour
	PasswordLinkTTL = 24 * time.Hour
	SetupTokenTTL   = 24 * time.Hour
	// SetupTokenReuse is how long a new setup token is shared by booting
	// replicas instead of being replaced.
	SetupTokenReuse = 5 * time.Minute

	maxEmailLen      = 254
	maxNameRunes     = 64
	minPasswordRunes = 8
	maxPasswordRunes = 256
	maxUserAgent     = 256
	maxInviteList    = 100
)

// Options configures a Service. Zero values use real time, random IDs and
// tokens, DefaultHashParams and teams off.
type Options struct {
	Now        func() time.Time
	NewID      func() string
	NewToken   func() string
	HashParams HashParams
	// Teams turns on multiple teams (ADR 0042) and team settings, from
	// [teams] enabled. Off, only the installation team is active:
	// multi-team operations return ErrTeamsDisabled, other teams' rows are
	// kept but dormant and their members without the installation team are
	// teamless.
	Teams bool
	// MemberContent deletes a removed member's private posts inside the
	// removal transaction (RemoveTeamMember with deletePrivate); nil
	// refuses that option. Deployed composition wires posts.
	MemberContent MemberContent
	// RateLimit limits password attempts per account and AllowClient's
	// actions per client address, from [rate_limit] enabled. Off, nothing
	// is counted or refused.
	RateLimit bool
}

// MemberContent is the content a team keeps per member, as the removal of
// a member sees it. DeletePrivateByAuthorTx deletes, in tx, authorID's
// posts in teamID the team cannot read, acting as actorID (a team admin
// the implementation re-checks in tx), and returns how many.
type MemberContent interface {
	DeletePrivateByAuthorTx(ctx context.Context, tx *store.WriteTx, teamID, actorID, authorID string) (int, error)
}

// Service is the identity API. It is safe for concurrent use.
type Service struct {
	db       *store.DB
	now      func() time.Time
	newID    func() string
	newToken func() string
	teams    bool
	content  MemberContent
	// rateLimit is Options.RateLimit.
	rateLimit bool
	// settings is the snapshot CurrentSettings returns (nil before any read).
	settings atomic.Pointer[Settings]
	hasher   *hasher
	// dummy is verified against for unknown emails so they cost as much as a
	// real check. It is made once here, not on a request's context: a
	// cancelled first request must not leave it empty for the process.
	dummy string
}

func NewService(db *store.DB, opts Options) *Service {
	s := &Service{
		db: db, now: opts.Now, newID: opts.NewID, newToken: opts.NewToken, teams: opts.Teams,
		content: opts.MemberContent, rateLimit: opts.RateLimit, hasher: newHasher(opts.HashParams),
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.newID == nil {
		s.newID = NewID
	}
	if s.newToken == nil {
		s.newToken = NewToken
	}
	// hash only fails when its context ends; Background never does.
	s.dummy, _ = s.hasher.hash(context.Background(), NewToken())
	return s
}

var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewID returns a random 12-char lowercase base32 id.
func NewID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return idEncoding.EncodeToString(b[:])[:12]
}

// NewToken returns a random 256-bit URL-safe token.
func NewToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// clock is the current time at the database's (microsecond) precision, so
// returned values equal what is read back.
func (s *Service) clock() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

type email struct{ display, normalized string }

func parseEmail(field, raw string) (email, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return email{}, invalid(field, "is required")
	}
	if len(v) > maxEmailLen {
		return email{}, invalid(field, "is too long")
	}
	a, err := mail.ParseAddress(v)
	if err != nil || a.Name != "" || a.Address != v {
		return email{}, invalid(field, "must be an email address like name@example.com")
	}
	return email{display: v, normalized: strings.ToLower(v)}, nil
}

func parseDisplayName(raw string) (string, error) {
	v := strings.Join(strings.Fields(raw), " ")
	if v == "" {
		return "", invalid("display_name", "is required")
	}
	if utf8.RuneCountInString(v) > maxNameRunes {
		return "", invalid("display_name", fmt.Sprintf("must be at most %d characters", maxNameRunes))
	}
	return v, nil
}

func validatePassword(field, pw, normalizedEmail string) error {
	n := utf8.RuneCountInString(pw)
	switch {
	case n < minPasswordRunes:
		return invalid(field, fmt.Sprintf("must be at least %d characters", minPasswordRunes))
	case n > maxPasswordRunes:
		return invalid(field, fmt.Sprintf("must be at most %d characters", maxPasswordRunes))
	case strings.EqualFold(strings.TrimSpace(pw), normalizedEmail):
		return invalid(field, "must not be your email address")
	}
	return nil
}

type newAccount struct {
	email email
	name  string
	hash  string
}

func (s *Service) prepareAccount(ctx context.Context, rawEmail, rawName, password string) (newAccount, error) {
	e, err := parseEmail("email", rawEmail)
	if err != nil {
		return newAccount{}, err
	}
	name, err := parseDisplayName(rawName)
	if err != nil {
		return newAccount{}, err
	}
	if err := validatePassword("password", password, e.normalized); err != nil {
		return newAccount{}, err
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return newAccount{}, err
	}
	return newAccount{email: e, name: name, hash: hash}, nil
}
