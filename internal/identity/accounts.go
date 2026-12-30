package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/flexdinesh/arto/internal/store"
)

// NeedsSetup reports whether no account exists yet.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	n, err := countUsers(ctx, s.db.Read)
	if err != nil {
		return false, err
	}
	return n == 0, nil
}

// Setup creates the first account as an admin with the current setup token
// (ErrSetupToken otherwise), which it uses up, and the installation team
// named TeamName with the account as its admin. It fails with ErrSetupDone
// once any account exists.
func (s *Service) Setup(ctx context.Context, in SetupInput) (User, error) {
	if need, err := s.NeedsSetup(ctx); err != nil {
		return User{}, err
	} else if !need {
		return User{}, ErrSetupDone
	}
	if ok, err := s.SetupTokenValid(ctx, in.SetupToken); err != nil {
		return User{}, err
	} else if !ok {
		return User{}, ErrSetupToken
	}
	teamName, err := parseTeamName("team_name", in.TeamName)
	if err != nil {
		return User{}, err
	}
	teamSlug, err := parseTeamSlug("team_slug", in.TeamSlug, teamName)
	if err != nil {
		return User{}, err
	}
	acct, err := s.prepareAccount(ctx, in.Email, in.DisplayName, in.Password)
	if err != nil {
		return User{}, err
	}
	now := s.clock()
	id := s.newID()
	var out User
	err = s.tx(ctx, func(tx *store.WriteTx) error {
		if n, err := countUsers(ctx, tx); err != nil {
			return err
		} else if n > 0 {
			return ErrSetupDone
		}
		if ok, err := setupTokenValid(ctx, tx, in.SetupToken, now); err != nil {
			return err
		} else if !ok {
			return ErrSetupToken
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM setup_token`); err != nil {
			return fmt.Errorf("identity: use setup token: %w", err)
		}
		if err := s.insertUser(ctx, tx, id, acct.email, acct.name, RoleAdmin, acct.hash, false, now); err != nil {
			return err
		}
		if err := store.CreateInstallationTeam(ctx, tx, id, teamName, teamSlug); err != nil {
			return fmt.Errorf("identity: %w", err)
		}
		out, err = getUser(ctx, tx, id)
		return err
	})
	if err != nil {
		return User{}, err
	}
	return out, nil
}

// PasswordSignup creates a web member with a password through a team
// invitation (ErrInviteRequired without one), which must be usable and for
// the email (ErrInviteEmail; it stays usable). It needs the PasswordSignup
// setting, read in the signup's transaction (else
// ErrPasswordSignupDisabled). The invitation is used and its membership
// added in the same transaction; a failed signup leaves it unused. The email
// is unverified. Until Setup has created the admin it fails with
// ErrSetupRequired.
func (s *Service) PasswordSignup(ctx context.Context, in PasswordSignupInput) (User, error) {
	if in.TeamInvite == "" {
		return User{}, ErrInviteRequired
	}
	acct, err := s.prepareAccount(ctx, in.Email, in.DisplayName, in.Password)
	if err != nil {
		return User{}, err
	}
	now := s.clock()
	id := s.newID()
	var out User
	err = s.tx(ctx, func(tx *store.WriteTx) error {
		if n, err := countUsers(ctx, tx); err != nil {
			return err
		} else if n == 0 {
			return ErrSetupRequired
		}
		v, err := readSettings(ctx, tx)
		if err != nil {
			return err
		}
		if !v.PasswordSignup {
			return ErrPasswordSignupDisabled
		}
		inv, err := s.checkTeamInvite(ctx, tx, in.TeamInvite, acct.email.normalized, now)
		if err != nil {
			return err
		}
		if err := s.insertUser(ctx, tx, id, acct.email, acct.name, RoleMember, acct.hash, false, now); err != nil {
			return err
		}
		if err := s.joinByTeamInvite(ctx, tx, inv, id, now); err != nil {
			return err
		}
		out, err = getUser(ctx, tx, id)
		return err
	})
	if err != nil {
		return User{}, err
	}
	return out, nil
}

// Login checks an email and password. Any user with a password signs in,
// whatever the PasswordSignup setting. Unknown emails, users without a
// password and wrong passwords all return ErrInvalidCredentials;
// ErrDisabled and a *NoTeamError (an account other than an instance admin
// without team access) are only reported after a correct password. With
// Options.RateLimit, repeated failures for one email return a
// *ThrottleError.
func (s *Service) Login(ctx context.Context, rawEmail, password string) (User, error) {
	normalized := strings.ToLower(strings.TrimSpace(rawEmail))
	key := "login:" + normalized
	now := s.clock()
	if err := s.throttleAttempt(ctx, key, passwordLimit, now); err != nil {
		return User{}, err
	}
	u, err := scanUser(s.db.Read.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.email_normalized = $1`, normalized))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return User{}, fmt.Errorf("identity: find user: %w", err)
	}
	var hash string
	if err == nil {
		if hash, err = passwordHash(ctx, s.db.Read, u.ID); err != nil {
			return User{}, err
		}
	}
	if hash == "" {
		// Spend the same time as a real check so response time does not
		// reveal whether the email is registered.
		_, _, _ = s.hasher.verify(ctx, s.dummy, password)
		return User{}, ErrInvalidCredentials
	}
	ok, rehash, err := s.hasher.verify(ctx, hash, password)
	if err != nil {
		return User{}, err
	}
	if !ok {
		return User{}, ErrInvalidCredentials
	}
	if err := s.throttleReset(ctx, key); err != nil {
		return User{}, err
	}
	if u.Disabled {
		return User{}, ErrDisabled
	}
	if err := s.requireTeamAccess(ctx, u); err != nil {
		return User{}, err
	}
	if rehash {
		if h, err := s.hasher.hash(ctx, password); err == nil {
			w, err := s.writer(ctx)
			if err != nil {
				return User{}, err
			}
			if err := s.setPassword(ctx, w, u.ID, h, now); err != nil {
				return User{}, err
			}
		}
	}
	return u, nil
}

// User returns the account with id.
func (s *Service) User(ctx context.Context, id string) (User, error) {
	return getUser(ctx, s.db.Read, id)
}

// UserByEmail returns the account with rawEmail, compared
// case-insensitively, or ErrNotFound.
func (s *Service) UserByEmail(ctx context.Context, rawEmail string) (User, error) {
	u, err := scanUser(s.db.Read.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.email_normalized = $1`, strings.ToLower(strings.TrimSpace(rawEmail))))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("identity: find user by email: %w", err)
	}
	return u, nil
}

// SetDisplayName changes a user's display name.
func (s *Service) SetDisplayName(ctx context.Context, userID, rawName string) (User, error) {
	name, err := parseDisplayName(rawName)
	if err != nil {
		return User{}, err
	}
	var out User
	err = s.tx(ctx, func(tx *store.WriteTx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET display_name = $1, updated_at = $2 WHERE id = $3`,
			name, s.db.TimeArg(s.clock()), userID)
		if err != nil {
			return fmt.Errorf("identity: set display name: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("identity: set display name: %w", err)
		} else if n == 0 {
			return ErrNotFound
		}
		out, err = getUser(ctx, tx, userID)
		return err
	})
	return out, err
}

// HasPassword reports whether the user has a password, so a password form
// is worth showing (ChangePassword refuses users without one).
func (s *Service) HasPassword(ctx context.Context, userID string) (bool, error) {
	hash, err := passwordHash(ctx, s.db.Read, userID)
	return hash != "", err
}

// ChangePassword replaces a user's password after checking the current one,
// and ends every other session (all but the one whose token is keepToken).
// A user without a password has none to change: ErrForbidden.
func (s *Service) ChangePassword(ctx context.Context, userID, current, next, keepToken string) error {
	key := "password:" + userID
	now := s.clock()
	u, err := getUser(ctx, s.db.Read, userID)
	if err != nil {
		return err
	}
	hash, err := passwordHash(ctx, s.db.Read, userID)
	if err != nil {
		return err
	}
	if hash == "" {
		return ErrForbidden
	}
	if err := s.throttleAttempt(ctx, key, passwordLimit, now); err != nil {
		return err
	}
	ok, _, err := s.hasher.verify(ctx, hash, current)
	if err != nil {
		return err
	}
	if !ok {
		return invalid("current_password", "is incorrect")
	}
	if err := s.throttleReset(ctx, key); err != nil {
		return err
	}
	if err := validatePassword("new_password", next, strings.ToLower(u.Email)); err != nil {
		return err
	}
	newHash, err := s.hasher.hash(ctx, next)
	if err != nil {
		return err
	}
	var keep []byte
	if keepToken != "" {
		keep = hashToken(keepToken)
	}
	return s.tx(ctx, func(tx *store.WriteTx) error {
		if err := s.setPassword(ctx, tx, userID, newHash, now); err != nil {
			return err
		}
		if err := s.revokeUserOAuthConnections(ctx, tx, userID, now); err != nil {
			return err
		}
		return deleteSessions(ctx, tx, userID, keep)
	})
}

// requireTeamAccess returns a *NoTeamError unless u is an instance admin or
// belongs to an active team.
func (s *Service) requireTeamAccess(ctx context.Context, u User) error {
	if u.IsAdmin() {
		return nil
	}
	ok, err := s.hasActiveMembership(ctx, s.db.Read, u.ID)
	if err != nil {
		return err
	}
	if !ok {
		return &NoTeamError{User: u}
	}
	return nil
}
