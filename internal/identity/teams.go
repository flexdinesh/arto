package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/store"
)

// Teams (ADR 0042): named teams with a slug, admin and member roles, entered
// only through single-use, email-bound team invitations (or added directly
// when an instance admin creates a team for an existing account). Instance
// admins create teams (canCreateTeam) and recover a team with no enabled
// admin, but get no membership from it. Every operation is scoped to its
// actor and rechecks the actor, team and role inside its write transaction.
//
// With Options.Teams off only the installation team (installation.team_id)
// is active: other teams are dormant, their rows kept, and their members are
// teamless unless they also belong to the installation team. Team settings
// operations (TeamRoster, roles, removal, leaving) need the flag; the
// installation team is an ordinary team there.

const maxTeamNameRunes = 80

// TeamRole is a role within one team, independent of the instance Role.
type TeamRole string

const (
	TeamAdmin  TeamRole = "admin"
	TeamMember TeamRole = "member"
)

func parseTeamRole(r TeamRole) error {
	if r != TeamAdmin && r != TeamMember {
		return invalid("role", "must be admin or member")
	}
	return nil
}

var (
	// ErrTeamsDisabled is a multi-team operation while [teams] is off.
	ErrTeamsDisabled = errors.New("identity: teams are turned off")
	// ErrTeamAdminRequired is a team admin operation by a team member.
	ErrTeamAdminRequired = errors.New("identity: team admin role required")
	// ErrLastTeamAdmin refuses to let the last enabled admin leave, be
	// removed or be demoted.
	ErrLastTeamAdmin = errors.New("identity: a team must keep at least one enabled admin; make another member an admin first")
	// ErrTeamHasAdmin refuses an admin invitation from an instance admin
	// while the team has an enabled admin.
	ErrTeamHasAdmin = errors.New("identity: the team already has an enabled admin")
	// ErrTeamMember is an invitation for, or accepted by, someone already in
	// the team with that role.
	ErrTeamMember = errors.New("identity: already a member of this team")
	// ErrTeamInvitePending refuses a member invitation for an address with a
	// pending admin invitation.
	ErrTeamInvitePending = errors.New("identity: an admin invitation for this address is pending")
	// ErrTeamInviteUsed is a team invitation that was already accepted.
	ErrTeamInviteUsed = fmt.Errorf("%w: team invitation already accepted", ErrInviteInvalid)
	// ErrTeamInviteExpired is an unused team invitation past its expiry.
	ErrTeamInviteExpired = fmt.Errorf("%w: team invitation expired", ErrInviteInvalid)
	// ErrTeamSlugTaken is a team slug another team already uses.
	ErrTeamSlugTaken = errors.New("identity: team slug already in use")
)

// Team is a named team. Its ID is authoritative; names need not be unique,
// slugs are.
type Team struct {
	ID                string
	Slug              string
	Name              string
	DefaultVisibility string
	CreatedAt         time.Time
}

const teamColumns = `t.id, t.slug, t.name, t.default_visibility, t.created_at`

func teamDest(t *Team) []any {
	return []any{&t.ID, &t.Slug, &t.Name, &t.DefaultVisibility, store.ScanTime(&t.CreatedAt)}
}

// Membership is the actor's own place in a team.
type Membership struct {
	Team     Team
	Role     TeamRole
	JoinedAt time.Time
}

// IsAdmin reports whether the membership has the team admin role.
func (m Membership) IsAdmin() bool { return m.Role == TeamAdmin }

// TeamMemberEntry is one roster row. Email is set only for the team's
// admins (TeamRoster).
type TeamMemberEntry struct {
	UserID      string
	DisplayName string
	Email       string
	Role        TeamRole
	Disabled    bool
	JoinedAt    time.Time
}

// TeamInvite is a single-use invitation into a team, bound to a normalized
// email. CreatedBy is a team admin or an instance admin.
type TeamInvite struct {
	ID        string
	TeamID    string
	Role      TeamRole
	Email     string
	CreatedBy string
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    time.Time // zero if unused
	RevokedAt time.Time // zero if not revoked
}

// Status returns the invitation's state at now.
func (i TeamInvite) Status(now time.Time) InviteStatus {
	return Invite{ExpiresAt: i.ExpiresAt, UsedAt: i.UsedAt, RevokedAt: i.RevokedAt}.Status(now)
}

// TeamRoster is a team's members and, for its admins, the pending (unused,
// unrevoked, possibly expired) invitations.
type TeamRoster struct {
	Team    Team
	Members []TeamMemberEntry
	Invites []TeamInvite
}

// TeamState is a team's provisioning state.
type TeamState string

const (
	// TeamPending has never had an accepted admin and grants nothing.
	TeamPending TeamState = "pending"
	// TeamActive has members, starting with an accepted admin.
	TeamActive TeamState = "active"
)

// AdminTeam is the provisioning metadata instance admins see: no member
// names or emails, only counts and the pending admin invitation.
type AdminTeam struct {
	Team  Team
	State TeamState
	// Installation marks the installation team: the one every account uses
	// while teams are off.
	Installation  bool
	Members       int
	Admins        int
	EnabledAdmins int
	// AdminInvite is the pending admin invitation (zero ID if none).
	AdminInvite TeamInvite
}

// TeamInviteView describes a usable invitation to its token holder.
type TeamInviteView struct {
	TeamID    string
	TeamName  string
	Role      TeamRole
	Email     string
	ExpiresAt time.Time
}

// For reports whether the invitation is addressed to u: u's email,
// normalized like the invitation's, is the invitation's. AcceptTeamInvite
// decides; this only lets a page say so before trying.
func (v TeamInviteView) For(u User) bool {
	return strings.ToLower(strings.TrimSpace(u.Email)) == v.Email
}

// CreateTeamInput creates a team. Slug is derived from Name when empty;
// AdminEmail is its first admin.
type CreateTeamInput struct {
	Name       string
	Slug       string
	AdminEmail string
}

// CreateTeamResult is a created team and its first admin: exactly one of
// AddedUserID (an existing account, added as admin) and Token (with Invite,
// an admin invitation for a new account; the only copy of the token) is set.
type CreateTeamResult struct {
	Team        Team
	AddedUserID string
	Invite      TeamInvite
	Token       string
}

// TeamUpdate changes a team's name, slug or default visibility; nil fields
// are kept.
type TeamUpdate struct {
	Name              *string
	Slug              *string
	DefaultVisibility *string
}

// TeamsEnabled reports whether multiple teams are on ([teams] enabled), so
// adapters can show or hide team pages and navigation. Every team operation
// still checks it itself.
func (s *Service) TeamsEnabled() bool { return s.teams }

func (s *Service) teamsOn() error {
	if !s.teams {
		return ErrTeamsDisabled
	}
	return nil
}

func parseTeamName(field, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	switch {
	case v == "":
		return "", invalid(field, "is required")
	case !utf8.ValidString(v) || strings.ContainsFunc(v, unicode.IsControl):
		return "", invalid(field, "must not contain control characters")
	case utf8.RuneCountInString(v) > maxTeamNameRunes:
		return "", invalid(field, fmt.Sprintf("must be at most %d characters", maxTeamNameRunes))
	}
	return v, nil
}

// Team slugs name a team in links.

// TeamSlugMessage is the validation message of an invalid team slug.
const TeamSlugMessage = "must be 2 to 40 characters: lowercase letters, digits and single hyphens, starting with a letter, and not a reserved word"

const maxTeamSlugLen = 40

// ReservedTeamSlugs are words no team slug may be (ADR 0042).
var ReservedTeamSlugs = []string{
	"admin", "api", "app", "auth", "join", "login", "logout", "media", "new", "og", "p",
	"settings", "setup", "signup", "static", "t", "team", "teams",
}

var teamSlugPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// ValidTeamSlug reports whether s is a valid team slug (TeamSlugMessage).
func ValidTeamSlug(s string) bool {
	return len(s) >= 2 && len(s) <= maxTeamSlugLen && teamSlugPattern.MatchString(s) &&
		!slices.Contains(ReservedTeamSlugs, s)
}

// parseTeamSlug normalizes a slug input (trimmed, lowercased); an empty one
// is derived from the team's name.
func parseTeamSlug(field, raw, name string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		v = deriveTeamSlug(name)
	}
	if !ValidTeamSlug(v) {
		return "", invalid(field, TeamSlugMessage)
	}
	return v, nil
}

// deriveTeamSlug turns a team name into a slug candidate: lowercase, runs of
// anything but ASCII letters and digits become one hyphen, leading
// non-letters and trailing hyphens are cut, at most 40 characters. It is ""
// when no valid slug results.
func deriveTeamSlug(name string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if hyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			hyphen = false
			b.WriteRune(r)
			continue
		}
		hyphen = true
	}
	v := strings.TrimLeftFunc(b.String(), func(r rune) bool { return r < 'a' || r > 'z' })
	if len(v) > maxTeamSlugLen {
		v = v[:maxTeamSlugLen]
	}
	v = strings.Trim(v, "-")
	if !ValidTeamSlug(v) {
		return ""
	}
	return v
}

// activeTeam is the SQL condition on teams alias for an active team: every
// team with [teams] on, only the installation team with it off.
func (s *Service) activeTeam(alias string) string {
	if s.teams {
		return "TRUE"
	}
	return alias + ".id = (SELECT team_id FROM installation WHERE id = 1)"
}

// hasActiveMembership reports whether userID belongs to an active team.
func (s *Service) hasActiveMembership(ctx context.Context, q querier, userID string) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM team_members m JOIN teams t ON t.id = m.team_id
		WHERE m.user_id = $1 AND `+s.activeTeam("t"), userID).Scan(&n); err != nil {
		return false, fmt.Errorf("identity: check team access: %w", err)
	}
	return n > 0, nil
}

// requireActive loads the enabled user id: ErrNotFound if missing,
// ErrDisabled if disabled.
func requireActive(ctx context.Context, q querier, id string) (User, error) {
	if err := requireUser(id); err != nil {
		return User{}, err
	}
	u, err := getUser(ctx, q, id)
	if err != nil {
		return User{}, err
	}
	if u.Disabled {
		return User{}, ErrDisabled
	}
	return u, nil
}

// getTeam returns the active team id, or ErrNotFound.
func (s *Service) getTeam(ctx context.Context, q querier, id string) (Team, error) {
	var t Team
	err := q.QueryRowContext(ctx, `SELECT `+teamColumns+` FROM teams t WHERE t.id = $1 AND `+s.activeTeam("t"), id).
		Scan(teamDest(&t)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("identity: get team: %w", err)
	}
	return t, nil
}

func installationTeamID(ctx context.Context, q querier) (string, error) {
	var id sql.NullString
	err := q.QueryRowContext(ctx, `SELECT team_id FROM installation WHERE id = 1`).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("identity: read installation team: %w", err)
	}
	return id.String, nil
}

func scanMembership(row scanner) (Membership, error) {
	var (
		m    Membership
		role string
	)
	if err := row.Scan(append(teamDest(&m.Team), &role, store.ScanTime(&m.JoinedAt))...); err != nil {
		return Membership{}, err
	}
	m.Role = TeamRole(role)
	return m, nil
}

// membership returns enabled userID's membership of the active team teamID,
// or ErrNotFound (also for disabled users and dormant or unknown teams).
func (s *Service) membership(ctx context.Context, q querier, teamID, userID string) (Membership, error) {
	m, err := scanMembership(q.QueryRowContext(ctx, `
		SELECT `+teamColumns+`, m.role, m.created_at
		FROM team_members m JOIN teams t ON t.id = m.team_id
		JOIN users u ON u.id = m.user_id AND u.disabled_at IS NULL
		WHERE m.team_id = $1 AND m.user_id = $2 AND `+s.activeTeam("t"), teamID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Membership{}, ErrNotFound
	}
	if err != nil {
		return Membership{}, fmt.Errorf("identity: get membership: %w", err)
	}
	return m, nil
}

// anyMembership returns userID's membership of the active team teamID
// whatever the account's status (a disabled member can still be removed or
// demoted), or ErrNotFound (also for dormant and unknown teams).
func (s *Service) anyMembership(ctx context.Context, q querier, teamID, userID string) (Membership, error) {
	m, err := scanMembership(q.QueryRowContext(ctx, `
		SELECT `+teamColumns+`, m.role, m.created_at
		FROM team_members m JOIN teams t ON t.id = m.team_id
		WHERE m.team_id = $1 AND m.user_id = $2 AND `+s.activeTeam("t"), teamID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Membership{}, ErrNotFound
	}
	if err != nil {
		return Membership{}, fmt.Errorf("identity: get membership: %w", err)
	}
	return m, nil
}

// memberOf checks that actorID is enabled and in the active team teamID.
func (s *Service) memberOf(ctx context.Context, q querier, actorID, teamID string) (Membership, error) {
	if _, err := requireActive(ctx, q, actorID); err != nil {
		return Membership{}, err
	}
	return s.anyMembership(ctx, q, teamID, actorID)
}

// adminOf checks that actorID is an enabled admin of the active team teamID.
func (s *Service) adminOf(ctx context.Context, q querier, actorID, teamID string) (Membership, error) {
	m, err := s.memberOf(ctx, q, actorID, teamID)
	if err != nil {
		return Membership{}, err
	}
	if !m.IsAdmin() {
		return Membership{}, ErrTeamAdminRequired
	}
	return m, nil
}

// enabledAdmins counts the team's enabled admins other than exceptID.
func enabledAdmins(ctx context.Context, q querier, teamID, exceptID string) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, `
		SELECT count(*) FROM team_members m JOIN users u ON u.id = m.user_id
		WHERE m.team_id = $1 AND m.role = 'admin' AND u.disabled_at IS NULL AND m.user_id <> $2`,
		teamID, exceptID).Scan(&n); err != nil {
		return 0, fmt.Errorf("identity: count team admins: %w", err)
	}
	return n, nil
}

// keepAdmin refuses to take the admin role from target (leaving, removal or
// demotion) when target is the team's last enabled admin.
func keepAdmin(ctx context.Context, tx *store.WriteTx, teamID string, target Membership, targetID string) error {
	if !target.IsAdmin() {
		return nil
	}
	u, err := getUser(ctx, tx, targetID)
	if err != nil {
		return err
	}
	if u.Disabled {
		return nil
	}
	n, err := enabledAdmins(ctx, tx, teamID, targetID)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLastTeamAdmin
	}
	return nil
}

// deleteMembership ends userID's membership of teamID. It is the one place
// memberships end (leave and removal). The member's posts stay in the team
// (ADR 0042).
func (s *Service) deleteMembership(ctx context.Context, tx *store.WriteTx, teamID, userID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, teamID, userID); err != nil {
		return fmt.Errorf("identity: delete membership: %w", err)
	}
	return nil
}

func (s *Service) insertMembership(ctx context.Context, tx *store.WriteTx, teamID, userID string, role TeamRole, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $4)`, teamID, userID, string(role), s.db.TimeArg(now)); err != nil {
		return fmt.Errorf("identity: insert membership: %w", err)
	}
	return nil
}

const teamInviteColumns = `id, team_id, role, email_normalized, created_by, created_at, expires_at, used_at, revoked_at`

func scanTeamInvite(s scanner) (TeamInvite, error) {
	var (
		i    TeamInvite
		role string
	)
	if err := s.Scan(&i.ID, &i.TeamID, &role, &i.Email, &i.CreatedBy, store.ScanTime(&i.CreatedAt),
		store.ScanTime(&i.ExpiresAt), store.ScanTime(&i.UsedAt), store.ScanTime(&i.RevokedAt)); err != nil {
		return TeamInvite{}, err
	}
	i.Role = TeamRole(role)
	return i, nil
}

func queryTeamInvites(ctx context.Context, q querier, query string, args ...any) ([]TeamInvite, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("identity: list team invites: %w", err)
	}
	defer rows.Close()
	var out []TeamInvite
	for rows.Next() {
		inv, err := scanTeamInvite(rows)
		if err != nil {
			return nil, fmt.Errorf("identity: scan team invite: %w", err)
		}
		out = append(out, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("identity: list team invites: %w", err)
	}
	return out, nil
}

func listTeamInvites(ctx context.Context, q querier, where string, args ...any) ([]TeamInvite, error) {
	return queryTeamInvites(ctx, q, `SELECT `+teamInviteColumns+` FROM team_invites
		WHERE used_at IS NULL AND revoked_at IS NULL AND `+where+` ORDER BY created_at DESC, id DESC`, args...)
}

// newTeamInvite issues an invitation for teamID, valid for InviteTTL.
func (s *Service) newTeamInvite(teamID string, role TeamRole, e email, actorID string, now time.Time) (TeamInvite, string) {
	return TeamInvite{
		ID: s.newID(), TeamID: teamID, Role: role, Email: e.normalized, CreatedBy: actorID,
		CreatedAt: now, ExpiresAt: now.Add(InviteTTL),
	}, s.newToken()
}

func (s *Service) insertTeamInvite(ctx context.Context, tx *store.WriteTx, inv TeamInvite, token string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO team_invites (id, token_hash, team_id, role, email_normalized, created_by, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		inv.ID, hashToken(token), inv.TeamID, string(inv.Role), inv.Email, inv.CreatedBy,
		s.db.TimeArg(inv.CreatedAt), s.db.TimeArg(inv.ExpiresAt))
	if err != nil {
		return fmt.Errorf("identity: insert team invite: %w", err)
	}
	return nil
}

// revokeTeamInvites revokes the team's pending invitations matching where
// (a condition on its remaining arguments, numbered from $3).
func (s *Service) revokeTeamInvites(ctx context.Context, tx *store.WriteTx, teamID string, now time.Time, where string, args ...any) error {
	_, err := tx.ExecContext(ctx, `UPDATE team_invites SET revoked_at = $1
		WHERE team_id = $2 AND used_at IS NULL AND revoked_at IS NULL AND `+where,
		append([]any{s.db.TimeArg(now), teamID}, args...)...)
	if err != nil {
		return fmt.Errorf("identity: revoke team invites: %w", err)
	}
	return nil
}

// Reads.

// InstallationTeam returns the installation team (installation.team_id), or
// ErrNotFound before setup.
func (s *Service) InstallationTeam(ctx context.Context) (Team, error) {
	var t Team
	err := s.db.Read.QueryRowContext(ctx, `SELECT `+teamColumns+`
		FROM teams t JOIN installation i ON i.team_id = t.id WHERE i.id = 1`).Scan(teamDest(&t)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("identity: get installation team: %w", err)
	}
	return t, nil
}

// Memberships lists the active teams of the enabled user userID with their
// role, by name. A disabled user has none.
func (s *Service) Memberships(ctx context.Context, userID string) ([]Membership, error) {
	if err := requireUser(userID); err != nil {
		return nil, err
	}
	rows, err := s.db.Read.QueryContext(ctx, `
		SELECT `+teamColumns+`, m.role, m.created_at
		FROM team_members m JOIN teams t ON t.id = m.team_id
		JOIN users u ON u.id = m.user_id AND u.disabled_at IS NULL
		WHERE m.user_id = $1 AND `+s.activeTeam("t")+`
		ORDER BY lower(t.name), t.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("identity: list memberships: %w", err)
	}
	defer rows.Close()
	var out []Membership
	for rows.Next() {
		m, err := scanMembership(rows)
		if err != nil {
			return nil, fmt.Errorf("identity: scan membership: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("identity: list memberships: %w", err)
	}
	return out, nil
}

// MembershipBySlug returns userID's membership of the active team with slug.
// A non-member, disabled user, dormant or unknown team is ErrNotFound.
func (s *Service) MembershipBySlug(ctx context.Context, userID, slug string) (Membership, error) {
	if err := requireUser(userID); err != nil {
		return Membership{}, err
	}
	if slug == "" {
		return Membership{}, invalid("team", "required")
	}
	var teamID string
	err := s.db.Read.QueryRowContext(ctx, `SELECT id FROM teams WHERE slug = $1`, slug).Scan(&teamID)
	if errors.Is(err, sql.ErrNoRows) {
		return Membership{}, ErrNotFound
	}
	if err != nil {
		return Membership{}, fmt.Errorf("identity: find team: %w", err)
	}
	return s.membership(ctx, s.db.Read, teamID, userID)
}

// MembershipByTeam returns userID's membership of the active team teamID.
// A non-member, disabled user, dormant or unknown team is ErrNotFound.
func (s *Service) MembershipByTeam(ctx context.Context, userID, teamID string) (Membership, error) {
	if err := requireUser(userID); err != nil {
		return Membership{}, err
	}
	if teamID == "" {
		return Membership{}, invalid("team", "required")
	}
	return s.membership(ctx, s.db.Read, teamID, userID)
}

// Team creation and settings.

// canCreateTeam is the one policy point for creating teams (ADR 0042):
// enabled instance admins only.
func canCreateTeam(ctx context.Context, q querier, actorID string) error {
	return requireAdmin(ctx, q, actorID)
}

// CreateTeam creates a team as actorID (canCreateTeam) with its first admin:
// an existing enabled account with AdminEmail is added as admin
// (ErrDisabled for a disabled one); otherwise an admin invitation for the
// address is issued. A slug in use is ErrTeamSlugTaken. The actor gains no
// membership.
func (s *Service) CreateTeam(ctx context.Context, actorID string, in CreateTeamInput) (CreateTeamResult, error) {
	if err := s.teamsOn(); err != nil {
		return CreateTeamResult{}, err
	}
	name, err := parseTeamName("name", in.Name)
	if err != nil {
		return CreateTeamResult{}, err
	}
	slug, err := parseTeamSlug("slug", in.Slug, name)
	if err != nil {
		return CreateTeamResult{}, err
	}
	e, err := parseEmail("email", in.AdminEmail)
	if err != nil {
		return CreateTeamResult{}, err
	}
	now := s.clock()
	team := Team{ID: s.newID(), Slug: slug, Name: name, DefaultVisibility: "private", CreatedAt: now}
	var out CreateTeamResult
	err = s.tx(ctx, func(tx *store.WriteTx) error {
		out = CreateTeamResult{Team: team}
		if err := canCreateTeam(ctx, tx, actorID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO teams (id, slug, name, default_visibility, created_at, updated_at)
			VALUES ($1, $2, $3, 'private', $4, $4)`, team.ID, team.Slug, team.Name, s.db.TimeArg(now)); store.IsUniqueViolation(err) {
			return ErrTeamSlugTaken
		} else if err != nil {
			return fmt.Errorf("identity: insert team: %w", err)
		}
		u, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.email_normalized = $1`, e.normalized))
		switch {
		case err == nil:
			if u.Disabled {
				return ErrDisabled
			}
			out.AddedUserID = u.ID
			return s.insertMembership(ctx, tx, team.ID, u.ID, TeamAdmin, now)
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("identity: find admin: %w", err)
		}
		inv, token := s.newTeamInvite(team.ID, TeamAdmin, e, actorID, now)
		out.Invite, out.Token = inv, token
		return s.insertTeamInvite(ctx, tx, inv, token)
	})
	if err != nil {
		return CreateTeamResult{}, err
	}
	return out, nil
}

// UpdateTeam changes an active team's settings as actorID. Name and slug
// change for the team's admins and instance admins; the default visibility
// (private or team) only for its admins. Anyone else outside the team gets
// ErrNotFound, a member ErrTeamAdminRequired. A slug in use is
// ErrTeamSlugTaken.
func (s *Service) UpdateTeam(ctx context.Context, actorID, teamID string, in TeamUpdate) (Team, error) {
	if err := s.teamsOn(); err != nil {
		return Team{}, err
	}
	var out Team
	err := s.tx(ctx, func(tx *store.WriteTx) error {
		actor, err := requireActive(ctx, tx, actorID)
		if err != nil {
			return err
		}
		t, err := s.getTeam(ctx, tx, teamID)
		if err != nil {
			return err
		}
		m, err := s.membership(ctx, tx, teamID, actorID)
		member := err == nil
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		switch {
		case member && m.IsAdmin():
		case in.DefaultVisibility != nil && member:
			return ErrTeamAdminRequired
		case in.DefaultVisibility != nil && actor.IsAdmin():
			return ErrTeamAdminRequired
		case actor.IsAdmin():
		case member:
			return ErrTeamAdminRequired
		default:
			return ErrNotFound
		}
		if in.Name != nil {
			if t.Name, err = parseTeamName("name", *in.Name); err != nil {
				return err
			}
		}
		if in.Slug != nil {
			if t.Slug, err = parseTeamSlug("slug", *in.Slug, t.Name); err != nil {
				return err
			}
		}
		if in.DefaultVisibility != nil {
			switch v := *in.DefaultVisibility; v {
			case "private", "team":
				t.DefaultVisibility = v
			default:
				return invalid("default_visibility", "must be private or team")
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE teams SET name = $1, slug = $2, default_visibility = $3, updated_at = $4
			WHERE id = $5`, t.Name, t.Slug, t.DefaultVisibility, s.db.TimeArg(s.clock()), t.ID); store.IsUniqueViolation(err) {
			return ErrTeamSlugTaken
		} else if err != nil {
			return fmt.Errorf("identity: update team: %w", err)
		}
		out = t
		return nil
	})
	if err != nil {
		return Team{}, err
	}
	return out, nil
}

// Instance admin operations: provisioning only, never membership.

// AdminTeams lists every team, the installation team included, by name,
// with its state, member counts and pending admin invitation. It names no
// members.
func (s *Service) AdminTeams(ctx context.Context, actorID string) ([]AdminTeam, error) {
	if err := s.teamsOn(); err != nil {
		return nil, err
	}
	q := s.db.Read
	if err := requireAdmin(ctx, q, actorID); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `
		SELECT `+teamColumns+`,
			(SELECT count(*) FROM team_members m WHERE m.team_id = t.id),
			(SELECT count(*) FROM team_members m WHERE m.team_id = t.id AND m.role = 'admin'),
			(SELECT count(*) FROM team_members m JOIN users u ON u.id = m.user_id
				WHERE m.team_id = t.id AND m.role = 'admin' AND u.disabled_at IS NULL),
			t.id = (SELECT team_id FROM installation WHERE id = 1)
		FROM teams t ORDER BY lower(t.name), t.id`)
	if err != nil {
		return nil, fmt.Errorf("identity: list teams: %w", err)
	}
	defer rows.Close()
	var out []AdminTeam
	for rows.Next() {
		var (
			a            AdminTeam
			installation sql.NullBool
		)
		if err := rows.Scan(append(teamDest(&a.Team), &a.Members, &a.Admins, &a.EnabledAdmins, &installation)...); err != nil {
			return nil, fmt.Errorf("identity: scan team: %w", err)
		}
		a.Installation = installation.Bool
		a.State = TeamPending
		if a.Members > 0 {
			a.State = TeamActive
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("identity: list teams: %w", err)
	}
	invites, err := listTeamInvites(ctx, q, `role = 'admin'`)
	if err != nil {
		return nil, err
	}
	for i := range out {
		for _, inv := range invites {
			if inv.TeamID == out[i].Team.ID {
				out[i].AdminInvite = inv
				break
			}
		}
	}
	return out, nil
}

// IssueAdminInvite issues an admin invitation for a pending team (bootstrap
// or reissue) or for a team with no enabled admin (recovery), replacing
// every pending admin invitation of the team and any pending invitation for
// the same address. A team with an enabled admin returns ErrTeamHasAdmin.
// actorID must be an enabled instance admin and gains no membership or
// access.
func (s *Service) IssueAdminInvite(ctx context.Context, actorID, teamID, rawEmail string) (TeamInvite, string, error) {
	if err := s.teamsOn(); err != nil {
		return TeamInvite{}, "", err
	}
	e, err := parseEmail("email", rawEmail)
	if err != nil {
		return TeamInvite{}, "", err
	}
	now := s.clock()
	inv, token := s.newTeamInvite(teamID, TeamAdmin, e, actorID, now)
	err = s.tx(ctx, func(tx *store.WriteTx) error {
		if err := requireAdmin(ctx, tx, actorID); err != nil {
			return err
		}
		if _, err := s.getTeam(ctx, tx, teamID); err != nil {
			return err
		}
		if n, err := enabledAdmins(ctx, tx, teamID, ""); err != nil {
			return err
		} else if n > 0 {
			return ErrTeamHasAdmin
		}
		if err := s.revokeTeamInvites(ctx, tx, teamID, now, `(role = 'admin' OR email_normalized = $3)`, e.normalized); err != nil {
			return err
		}
		return s.insertTeamInvite(ctx, tx, inv, token)
	})
	if err != nil {
		return TeamInvite{}, "", err
	}
	return inv, token, nil
}

// AdminRevokeTeamInvite cancels a pending invitation of the installation
// team (any role) or, with [teams] on, a pending admin invitation of a
// shared team. A pending team stays pending. Other member invitations are
// the team admins' (ErrNotFound here); revoking a used or revoked invitation
// is a no-op.
func (s *Service) AdminRevokeTeamInvite(ctx context.Context, actorID, inviteID string) error {
	now := s.clock()
	return s.tx(ctx, func(tx *store.WriteTx) error {
		if err := requireAdmin(ctx, tx, actorID); err != nil {
			return err
		}
		var teamID, role string
		err := tx.QueryRowContext(ctx, `SELECT team_id, role FROM team_invites WHERE id = $1`, inviteID).Scan(&teamID, &role)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("identity: find team invite: %w", err)
		}
		installation, err := installationTeamID(ctx, tx)
		if err != nil {
			return err
		}
		if teamID != installation {
			if err := s.teamsOn(); err != nil {
				return err
			}
			if role != string(TeamAdmin) {
				return ErrNotFound
			}
		}
		return s.revokeTeamInvites(ctx, tx, teamID, now, `id = $3`, inviteID)
	})
}

// InstallationInvites lists the installation team's invitations in every
// state, newest first, for the instance admin actorID.
func (s *Service) InstallationInvites(ctx context.Context, actorID string) ([]TeamInvite, error) {
	q := s.db.Read
	if err := requireAdmin(ctx, q, actorID); err != nil {
		return nil, err
	}
	return queryTeamInvites(ctx, q, `SELECT `+teamInviteColumns+` FROM team_invites
		WHERE team_id = (SELECT team_id FROM installation WHERE id = 1)
		ORDER BY created_at DESC, id DESC LIMIT $1`, maxInviteList)
}

// Team admin operations.

// TeamRoster returns the team's members, admins first, then by display
// name. Every enabled member may read it; emails and the pending
// invitations go only to the team's enabled admins (a member gets blank
// emails and no invitations). Anyone else gets ErrNotFound.
func (s *Service) TeamRoster(ctx context.Context, actorID, teamID string) (TeamRoster, error) {
	if err := s.teamsOn(); err != nil {
		return TeamRoster{}, err
	}
	q := s.db.Read
	m, err := s.memberOf(ctx, q, actorID, teamID)
	if err != nil {
		return TeamRoster{}, err
	}
	admin := m.IsAdmin()
	r := TeamRoster{Team: m.Team}
	rows, err := q.QueryContext(ctx, `
		SELECT m.user_id, u.display_name, u.email, m.role, u.disabled_at, m.created_at
		FROM team_members m JOIN users u ON u.id = m.user_id
		WHERE m.team_id = $1
		ORDER BY CASE m.role WHEN 'admin' THEN 0 ELSE 1 END, lower(u.display_name), m.user_id`, teamID)
	if err != nil {
		return TeamRoster{}, fmt.Errorf("identity: list team members: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			e        TeamMemberEntry
			role     string
			disabled time.Time
		)
		if err := rows.Scan(&e.UserID, &e.DisplayName, &e.Email, &role, store.ScanTime(&disabled), store.ScanTime(&e.JoinedAt)); err != nil {
			return TeamRoster{}, fmt.Errorf("identity: scan team member: %w", err)
		}
		if !admin {
			e.Email = ""
		}
		e.Role = TeamRole(role)
		e.Disabled = !disabled.IsZero()
		r.Members = append(r.Members, e)
	}
	if err := rows.Err(); err != nil {
		return TeamRoster{}, fmt.Errorf("identity: list team members: %w", err)
	}
	if !admin {
		return r, nil
	}
	if r.Invites, err = listTeamInvites(ctx, q, `team_id = $1`, teamID); err != nil {
		return TeamRoster{}, err
	}
	return r, nil
}

// InviteToTeam issues an invitation into the active team teamID with role
// for rawEmail, replacing pending invitations for the same address, and
// returns its token (the only copy). The actor must be an enabled admin of
// the team or, for a member invitation into the installation team with
// [teams] off, an enabled instance admin. Anyone else outside the team gets
// ErrNotFound, a member ErrTeamAdminRequired. Someone already in the team
// with that role is ErrTeamMember (a member may be invited as admin:
// accepting promotes); a member invitation while an admin invitation is
// pending is ErrTeamInvitePending. Issuing grants nothing; the invitation
// stays usable only while its issuer keeps that authority.
func (s *Service) InviteToTeam(ctx context.Context, actorID, teamID, rawEmail string, role TeamRole) (TeamInvite, string, error) {
	if err := parseTeamRole(role); err != nil {
		return TeamInvite{}, "", err
	}
	e, err := parseEmail("email", rawEmail)
	if err != nil {
		return TeamInvite{}, "", err
	}
	now := s.clock()
	inv, token := s.newTeamInvite(teamID, role, e, actorID, now)
	err = s.tx(ctx, func(tx *store.WriteTx) error {
		actor, err := requireActive(ctx, tx, actorID)
		if err != nil {
			return err
		}
		if _, err := s.getTeam(ctx, tx, teamID); err != nil {
			return err
		}
		m, err := s.membership(ctx, tx, teamID, actorID)
		member := err == nil
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if !member || !m.IsAdmin() {
			ok, err := s.installationInviter(ctx, tx, actor, teamID, role)
			if err != nil {
				return err
			}
			switch {
			case ok:
			case member:
				return ErrTeamAdminRequired
			default:
				return ErrNotFound
			}
		}
		var sameRole, adminInvites int
		if err := tx.QueryRowContext(ctx, `
			SELECT
				(SELECT count(*) FROM team_members m JOIN users u ON u.id = m.user_id
					WHERE m.team_id = $1 AND u.email_normalized = $2 AND (m.role = $3 OR $3 = 'member')),
				(SELECT count(*) FROM team_invites
					WHERE team_id = $1 AND email_normalized = $2 AND role = 'admin'
					AND used_at IS NULL AND revoked_at IS NULL)`,
			teamID, e.normalized, string(role)).Scan(&sameRole, &adminInvites); err != nil {
			return fmt.Errorf("identity: check team invitee: %w", err)
		}
		if sameRole > 0 {
			return ErrTeamMember
		}
		if role == TeamMember && adminInvites > 0 {
			return ErrTeamInvitePending
		}
		if err := s.revokeTeamInvites(ctx, tx, teamID, now, `email_normalized = $3`, e.normalized); err != nil {
			return err
		}
		return s.insertTeamInvite(ctx, tx, inv, token)
	})
	if err != nil {
		return TeamInvite{}, "", err
	}
	return inv, token, nil
}

// installationInviter reports whether actor, an enabled user, may invite
// into teamID with role as an instance admin: a member invitation into the
// installation team with [teams] off.
func (s *Service) installationInviter(ctx context.Context, q querier, actor User, teamID string, role TeamRole) (bool, error) {
	if s.teams || !actor.IsAdmin() || role != TeamMember {
		return false, nil
	}
	id, err := installationTeamID(ctx, q)
	if err != nil {
		return false, err
	}
	return id == teamID, nil
}

// RevokeTeamInvite revokes one of the team's pending invitations, either
// role, as a team admin; revoking a used or revoked invitation is a no-op.
func (s *Service) RevokeTeamInvite(ctx context.Context, actorID, teamID, inviteID string) error {
	if err := s.teamsOn(); err != nil {
		return err
	}
	now := s.clock()
	return s.tx(ctx, func(tx *store.WriteTx) error {
		if _, err := s.adminOf(ctx, tx, actorID, teamID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM team_invites
			WHERE id = $1 AND team_id = $2`, inviteID, teamID).Scan(&n); err != nil {
			return fmt.Errorf("identity: find team invite: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		return s.revokeTeamInvites(ctx, tx, teamID, now, `id = $3`, inviteID)
	})
}

// SetTeamMemberRole promotes an enabled member to admin or demotes an admin
// to member. Demoting the last enabled admin returns ErrLastTeamAdmin;
// setting the current role is a no-op.
func (s *Service) SetTeamMemberRole(ctx context.Context, actorID, teamID, userID string, role TeamRole) error {
	if err := s.teamsOn(); err != nil {
		return err
	}
	if err := parseTeamRole(role); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *store.WriteTx) error {
		if _, err := s.adminOf(ctx, tx, actorID, teamID); err != nil {
			return err
		}
		target, err := s.anyMembership(ctx, tx, teamID, userID)
		if err != nil {
			return err
		}
		if target.Role == role {
			return nil
		}
		if role == TeamAdmin {
			if _, err := requireActive(ctx, tx, userID); err != nil {
				return err
			}
		} else if err := keepAdmin(ctx, tx, teamID, target, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE team_members SET role = $1, updated_at = $2
			WHERE team_id = $3 AND user_id = $4`, string(role), s.db.TimeArg(s.clock()), teamID, userID); err != nil {
			return fmt.Errorf("identity: set team role: %w", err)
		}
		return nil
	})
}

// RemoveTeamMember removes a member or admin from the team. Removing the
// last enabled admin returns ErrLastTeamAdmin. With deletePrivate, the
// member's posts the team cannot read are deleted in the same transaction
// through Options.MemberContent, and their count is returned; either both
// happen or neither does.
func (s *Service) RemoveTeamMember(ctx context.Context, actorID, teamID, userID string, deletePrivate bool) (int, error) {
	if err := s.teamsOn(); err != nil {
		return 0, err
	}
	if deletePrivate && s.content == nil {
		return 0, errors.New("identity: deleting a member's private posts needs Options.MemberContent")
	}
	var deleted int
	err := s.tx(ctx, func(tx *store.WriteTx) error {
		deleted = 0
		if _, err := s.adminOf(ctx, tx, actorID, teamID); err != nil {
			return err
		}
		target, err := s.anyMembership(ctx, tx, teamID, userID)
		if err != nil {
			return err
		}
		if err := keepAdmin(ctx, tx, teamID, target, userID); err != nil {
			return err
		}
		if err := s.deleteMembership(ctx, tx, teamID, userID); err != nil {
			return err
		}
		if !deletePrivate {
			return nil
		}
		n, err := s.content.DeletePrivateByAuthorTx(ctx, tx, teamID, actorID, userID)
		if err != nil {
			return fmt.Errorf("identity: delete member's private posts: %w", err)
		}
		deleted = n
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// Member operations.

// LeaveTeam ends the actor's membership. The last enabled admin gets
// ErrLastTeamAdmin.
func (s *Service) LeaveTeam(ctx context.Context, actorID, teamID string) error {
	if err := s.teamsOn(); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *store.WriteTx) error {
		m, err := s.memberOf(ctx, tx, actorID, teamID)
		if err != nil {
			return err
		}
		if err := keepAdmin(ctx, tx, teamID, m, actorID); err != nil {
			return err
		}
		return s.deleteMembership(ctx, tx, teamID, actorID)
	})
}

// Invitation tokens.

// activeTeamInvite loads the usable team invitation for token: unused,
// unrevoked, unexpired, for an active team and still backed by its issuer's
// authority (an enabled admin of the team or an enabled instance admin). A
// used one is ErrTeamInviteUsed, an expired one ErrTeamInviteExpired (both
// wrap ErrInviteInvalid), one for a dormant team ErrNotFound; anything else
// is ErrInviteInvalid.
func (s *Service) activeTeamInvite(ctx context.Context, q querier, token string, now time.Time) (TeamInvite, error) {
	if token == "" {
		return TeamInvite{}, ErrInviteInvalid
	}
	inv, err := scanTeamInvite(q.QueryRowContext(ctx,
		`SELECT `+teamInviteColumns+` FROM team_invites WHERE token_hash = $1`, hashToken(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return TeamInvite{}, ErrInviteInvalid
	}
	if err != nil {
		return TeamInvite{}, fmt.Errorf("identity: get team invite: %w", err)
	}
	if _, err := s.getTeam(ctx, q, inv.TeamID); err != nil {
		return TeamInvite{}, err
	}
	switch inv.Status(now) {
	case InviteActive:
	case InviteUsed:
		return TeamInvite{}, ErrTeamInviteUsed
	case InviteExpired:
		return TeamInvite{}, ErrTeamInviteExpired
	default:
		return TeamInvite{}, ErrInviteInvalid
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM users u WHERE u.id = $1 AND u.disabled_at IS NULL
		AND (u.role = $2 OR EXISTS (SELECT 1 FROM team_members m
			WHERE m.team_id = $3 AND m.user_id = u.id AND m.role = 'admin'))`,
		inv.CreatedBy, string(RoleAdmin), inv.TeamID).Scan(&n); err != nil {
		return TeamInvite{}, fmt.Errorf("identity: check team invite issuer: %w", err)
	}
	if n == 0 {
		return TeamInvite{}, ErrInviteInvalid
	}
	return inv, nil
}

// TeamInviteByToken describes the usable team invitation for token to its
// holder. It changes nothing: no membership, no use.
func (s *Service) TeamInviteByToken(ctx context.Context, token string) (TeamInviteView, error) {
	q := s.db.Read
	inv, err := s.activeTeamInvite(ctx, q, token, s.clock())
	if err != nil {
		return TeamInviteView{}, err
	}
	t, err := s.getTeam(ctx, q, inv.TeamID)
	if err != nil {
		return TeamInviteView{}, err
	}
	return TeamInviteView{TeamID: t.ID, TeamName: t.Name, Role: inv.Role, Email: inv.Email, ExpiresAt: inv.ExpiresAt}, nil
}

// TeamInviteMembership returns the actor's membership of the team a team
// invitation token is for, whatever the invitation's state, so someone
// following a link they already accepted learns they are in. An unknown
// token, a dormant team or an actor outside that team is ErrNotFound.
func (s *Service) TeamInviteMembership(ctx context.Context, actorID, token string) (Membership, error) {
	if token == "" {
		return Membership{}, ErrNotFound
	}
	q := s.db.Read
	var teamID string
	err := q.QueryRowContext(ctx, `SELECT team_id FROM team_invites WHERE token_hash = $1`, hashToken(token)).Scan(&teamID)
	if errors.Is(err, sql.ErrNoRows) {
		return Membership{}, ErrNotFound
	}
	if err != nil {
		return Membership{}, fmt.Errorf("identity: find team invite: %w", err)
	}
	if _, err := requireActive(ctx, q, actorID); err != nil {
		return Membership{}, err
	}
	return s.membership(ctx, q, teamID, actorID)
}

// checkTeamInvite is the first half of a signup through a team invitation:
// the usable invitation for token, which must be for normalizedEmail
// (ErrInviteEmail otherwise; it stays usable).
func (s *Service) checkTeamInvite(ctx context.Context, tx *store.WriteTx, token, normalizedEmail string, now time.Time) (TeamInvite, error) {
	inv, err := s.activeTeamInvite(ctx, tx, token, now)
	if err != nil {
		return TeamInvite{}, err
	}
	if inv.Email != normalizedEmail {
		return TeamInvite{}, ErrInviteEmail
	}
	return inv, nil
}

// joinByTeamInvite is the second half, after the account userID is
// inserted: it uses the invitation and adds the membership with its role,
// joining only the invitation's team.
func (s *Service) joinByTeamInvite(ctx context.Context, tx *store.WriteTx, inv TeamInvite, userID string, now time.Time) error {
	if err := s.useTeamInvite(ctx, tx, inv.ID, now); err != nil {
		return err
	}
	return s.insertMembership(ctx, tx, inv.TeamID, userID, inv.Role, now)
}

// useTeamInvite marks the invitation used before any membership changes: a
// racing redemption then conflicts on this row (and retries into
// ErrInviteInvalid) instead of on the membership key.
func (s *Service) useTeamInvite(ctx context.Context, tx *store.WriteTx, id string, now time.Time) error {
	res, err := tx.ExecContext(ctx, `UPDATE team_invites SET used_at = $1
		WHERE id = $2 AND used_at IS NULL AND revoked_at IS NULL`, s.db.TimeArg(now), id)
	if err != nil {
		return fmt.Errorf("identity: use team invite: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("identity: use team invite: %w", err)
	} else if n != 1 {
		return ErrInviteInvalid
	}
	return nil
}

// AcceptTeamInvite redeems the team invitation for token for userID, who
// must be enabled (ErrDisabled) and have the invitation's normalized email
// (ErrInviteEmail; the invitation stays usable). Holding the token is the
// issuer's delegated check of the recipient, not proof of the mailbox:
// email_verified_at is never set. It adds the membership with the
// invitation's role, or promotes a member through an admin invitation;
// someone already in the team with that role gets ErrTeamMember. The first
// accepted admin activates a pending team.
func (s *Service) AcceptTeamInvite(ctx context.Context, userID, token string) (Membership, error) {
	if err := requireUser(userID); err != nil {
		return Membership{}, err
	}
	var out Membership
	err := s.tx(ctx, func(tx *store.WriteTx) error {
		now := s.clock()
		if _, err := requireActive(ctx, tx, userID); err != nil {
			return err
		}
		var normalized string
		if err := tx.QueryRowContext(ctx, `SELECT email_normalized FROM users WHERE id = $1`, userID).Scan(&normalized); err != nil {
			return fmt.Errorf("identity: read email: %w", err)
		}
		inv, err := s.checkTeamInvite(ctx, tx, token, normalized, now)
		if err != nil {
			return err
		}
		if err := s.useTeamInvite(ctx, tx, inv.ID, now); err != nil {
			return err
		}
		current, err := s.membership(ctx, tx, inv.TeamID, userID)
		switch {
		case errors.Is(err, ErrNotFound):
			if err := s.insertMembership(ctx, tx, inv.TeamID, userID, inv.Role, now); err != nil {
				return err
			}
		case err != nil:
			return err
		case current.Role == TeamMember && inv.Role == TeamAdmin:
			if _, err := tx.ExecContext(ctx, `UPDATE team_members SET role = 'admin', updated_at = $1
				WHERE team_id = $2 AND user_id = $3`, s.db.TimeArg(now), inv.TeamID, userID); err != nil {
				return fmt.Errorf("identity: promote member: %w", err)
			}
		default:
			return ErrTeamMember
		}
		out, err = s.membership(ctx, tx, inv.TeamID, userID)
		return err
	})
	if err != nil {
		return Membership{}, err
	}
	return out, nil
}
