// Package identity implements users, teams, Google identities, password
// credentials, sessions and single-use links (team invitations, set-password
// links). It is transport-free: adapters resolve cookies or headers into calls
// on Service.
//
// Accounts are invite-only (ADR 0042): the first one comes from Setup, every
// other from a team invitation, used in the signup's transaction. A password
// signup also needs the PasswordSignup setting. Any user with a password
// signs in with it, but only with access to a team (instance admins sign in
// without one, to reach admin). Admin ops take the acting user and check the
// role themselves.
package identity

import (
	"errors"
	"fmt"
	"time"
)

// Role is a user's instance-wide role.
type Role string

const (
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
)

func parseRole(r Role) error {
	if r != RoleMember && r != RoleAdmin {
		return invalid("role", "must be member or admin")
	}
	return nil
}

var (
	ErrNotFound           = errors.New("identity: not found")
	ErrEmailTaken         = errors.New("identity: email already registered")
	ErrInvalidCredentials = errors.New("identity: invalid email or password")
	ErrThrottled          = errors.New("identity: too many attempts")
	ErrInviteRequired     = errors.New("identity: an invite is required")
	ErrInviteInvalid      = errors.New("identity: invite or link is invalid, used, expired or revoked")
	// ErrInviteEmail is a signup whose Google email is not the invite's.
	ErrInviteEmail = errors.New("identity: the invite is for a different email address")
	// ErrEmailUnverified is a Google profile whose email Google has not
	// verified.
	ErrEmailUnverified = errors.New("identity: email address not verified by Google")
	// ErrGoogleLinked is a signup with a Google account that already has a
	// arto account.
	ErrGoogleLinked = errors.New("identity: this Google account already has an account")
	// ErrNoAccount is a Google sign-in with no linked account.
	ErrNoAccount     = errors.New("identity: no account for this Google account")
	ErrSetupDone     = errors.New("identity: setup already completed")
	ErrSetupToken    = errors.New("identity: setup token is missing or wrong")
	ErrSetupRequired = errors.New("identity: admin setup required")
	ErrForbidden     = errors.New("identity: admin role required")
	ErrDisabled      = errors.New("identity: account disabled")
	// ErrPasswordSignupDisabled is a web password signup while the
	// PasswordSignup setting is off.
	ErrPasswordSignupDisabled = errors.New("identity: signing up with a password is turned off")
	// ErrNoTeam is a sign-in or session of an account with no active team
	// membership (instance admins excepted). See NoTeamError.
	ErrNoTeam = errors.New("identity: this account has no team access")
)

// NoTeamError is a sign-in with verified credentials by an account without
// team access. It matches ErrNoTeam with errors.Is and carries the verified
// user, so an adapter can accept a team invitation the user is following
// before signing them in.
type NoTeamError struct {
	User User
}

func (e *NoTeamError) Error() string { return ErrNoTeam.Error() }

func (e *NoTeamError) Unwrap() error { return ErrNoTeam }

// ValidationError reports an invalid input field. Use errors.As to detect it.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, msg string) error { return &ValidationError{Field: field, Message: msg} }

// requireUser rejects an empty user id on ops scoped to one user's data.
func requireUser(userID string) error {
	if userID == "" {
		return invalid("user", "required")
	}
	return nil
}

// ThrottleError is returned when too many attempts failed recently. It
// matches ErrThrottled with errors.Is.
type ThrottleError struct {
	RetryAfter time.Duration
}

func (e *ThrottleError) Error() string {
	return fmt.Sprintf("%v: retry in %s", ErrThrottled, e.RetryAfter.Round(time.Second))
}

func (e *ThrottleError) Unwrap() error { return ErrThrottled }

// User is an account. LastSeenAt and Teams are only populated by Users.
type User struct {
	ID            string
	Email         string
	DisplayName   string
	Role          Role
	EmailVerified bool
	Disabled      bool
	CreatedAt     time.Time
	LastSeenAt    time.Time // zero if never seen or not loaded
	Teams         int       // team memberships, dormant teams included; zero if not loaded
}

// IsAdmin reports whether the user has the admin role.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// Session is a newly started session. Token is the only copy of the secret.
type Session struct {
	Token     string
	ExpiresAt time.Time
}

// InviteKind is the kind of an invites row: only set-password links remain.
type InviteKind string

const (
	InviteSetPassword InviteKind = "set_password"
)

// InviteStatus is an invite's state at a point in time.
type InviteStatus string

const (
	InviteActive  InviteStatus = "active"
	InviteUsed    InviteStatus = "used"
	InviteExpired InviteStatus = "expired"
	InviteRevoked InviteStatus = "revoked"
)

// Invite is a single-use set-password link for UserID.
type Invite struct {
	ID        string
	Kind      InviteKind
	Email     string
	UserID    string
	CreatedBy string
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    time.Time // zero if unused
	RevokedAt time.Time // zero if not revoked
}

// Status returns the invite's state at now.
func (i Invite) Status(now time.Time) InviteStatus {
	switch {
	case !i.UsedAt.IsZero():
		return InviteUsed
	case !i.RevokedAt.IsZero():
		return InviteRevoked
	case !now.Before(i.ExpiresAt):
		return InviteExpired
	}
	return InviteActive
}

// SetupInput creates the first (admin) account and the installation team
// it administers. TeamSlug is derived from TeamName when empty.
type SetupInput struct {
	Email       string
	DisplayName string
	Password    string
	SetupToken  string
	TeamName    string
	TeamSlug    string
}

// GoogleProfile is the Google account a user signs up or signs in with,
// as Google reported it. Subject is Google's stable account id; accounts are
// linked by it, never by email.
type GoogleProfile struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
}

// SignupInput creates an account from a team invitation token (used up,
// joining its team) and the Google account accepting it.
type SignupInput struct {
	TeamInvite string
	Google     GoogleProfile
}

// PasswordSignupInput creates an account with a password from a team
// invitation token (used up, joining its team).
type PasswordSignupInput struct {
	Email       string
	DisplayName string
	Password    string
	TeamInvite  string
}

// UserStats counts accounts and installation-team invitations for the admin
// overview.
type UserStats struct {
	Members  int // accounts with the member role
	Admins   int // accounts with the admin role
	Disabled int // disabled accounts of any role
	// Active7d is the number of users with a session used in the last 7 days.
	Active7d int
	// ActiveInvites is the number of usable installation-team invitations.
	ActiveInvites int
}
