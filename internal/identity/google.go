package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/store"
)

// Google accounts: signup through an email-locked team invitation with a
// Google account, and sign-in with that Google account, matched by its
// subject only.

// Signup creates a member from a team invitation (ErrInviteRequired without
// one) and the Google account accepting it. The invitation must be usable
// and for the Google email (compared case-insensitively), which Google must
// have verified; it is used and its membership added in the signup's
// transaction. Until Setup has created the admin it fails with
// ErrSetupRequired, so signup can never create the first account.
func (s *Service) Signup(ctx context.Context, in SignupInput) (User, error) {
	if in.TeamInvite == "" {
		return User{}, ErrInviteRequired
	}
	p, err := parseGoogleProfile(in.Google)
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
		inv, err := s.checkTeamInvite(ctx, tx, in.TeamInvite, p.email.normalized, now)
		if err != nil {
			return err
		}
		if out, err = s.insertGoogleUser(ctx, tx, id, p, now); err != nil {
			return err
		}
		return s.joinByTeamInvite(ctx, tx, inv, id, now)
	})
	if err != nil {
		return User{}, err
	}
	return out, nil
}

// insertGoogleUser adds a member with a verified email linked to the Google
// account p: ErrGoogleLinked when p already has an account, ErrEmailTaken
// when its email does.
func (s *Service) insertGoogleUser(ctx context.Context, tx *store.WriteTx, id string, p googleAccount, now time.Time) (User, error) {
	if _, err := googleUserID(ctx, tx, p.subject); err == nil {
		return User{}, ErrGoogleLinked
	} else if !errors.Is(err, ErrNotFound) {
		return User{}, err
	}
	if err := s.insertUser(ctx, tx, id, p.email, p.name, RoleMember, "", true, now); err != nil {
		return User{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO google_identities (subject, user_id, email, created_at, last_login_at) VALUES ($1, $2, $3, $4, $4)`,
		p.subject, id, p.email.display, s.db.TimeArg(now)); store.IsUniqueViolation(err) {
		return User{}, ErrGoogleLinked
	} else if err != nil {
		return User{}, fmt.Errorf("identity: insert Google identity: %w", err)
	}
	return getUser(ctx, tx, id)
}

// GoogleSignIn returns the account linked to the Google account's subject:
// ErrNoAccount when none is, ErrDisabled when it is disabled, a
// *NoTeamError when it has no team access (instance admins excepted). The
// email is never used to find an account.
func (s *Service) GoogleSignIn(ctx context.Context, g GoogleProfile) (User, error) {
	subject := strings.TrimSpace(g.Subject)
	if subject == "" {
		return User{}, invalid("subject", "is required")
	}
	userID, err := googleUserID(ctx, s.db.Read, subject)
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrNoAccount
	}
	if err != nil {
		return User{}, err
	}
	u, err := getUser(ctx, s.db.Read, userID)
	if err != nil {
		return User{}, err
	}
	if u.Disabled {
		return User{}, ErrDisabled
	}
	if err := s.requireTeamAccess(ctx, u); err != nil {
		return User{}, err
	}
	w, err := s.writer(ctx)
	if err != nil {
		return User{}, err
	}
	if _, err := w.ExecContext(ctx, `UPDATE google_identities SET last_login_at = $1 WHERE subject = $2`,
		s.db.TimeArg(s.clock()), subject); err != nil {
		return User{}, fmt.Errorf("identity: touch Google identity: %w", err)
	}
	return u, nil
}

func googleUserID(ctx context.Context, q querier, subject string) (string, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT user_id FROM google_identities WHERE subject = $1`, subject).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("identity: find Google identity: %w", err)
	}
	return id, nil
}

type googleAccount struct {
	subject string
	email   email
	name    string
}

// parseGoogleProfile checks what Google reported. The display name falls
// back to the email's local part and is cut to the display name limit; it
// can be changed in settings.
func parseGoogleProfile(g GoogleProfile) (googleAccount, error) {
	subject := strings.TrimSpace(g.Subject)
	if subject == "" {
		return googleAccount{}, invalid("subject", "is required")
	}
	e, err := parseEmail("email", g.Email)
	if err != nil {
		return googleAccount{}, err
	}
	if !g.EmailVerified {
		return googleAccount{}, ErrEmailUnverified
	}
	name := strings.Join(strings.Fields(g.Name), " ")
	if name == "" {
		name, _, _ = strings.Cut(e.display, "@")
	}
	if utf8.RuneCountInString(name) > maxNameRunes {
		name = strings.TrimSpace(string([]rune(name)[:maxNameRunes]))
	}
	return googleAccount{subject: subject, email: e, name: name}, nil
}
