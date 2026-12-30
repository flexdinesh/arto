package account

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
)

// ---------- team invitations ----------

// A team invitation link (/join/{token}) is copied by its issuer and sent
// privately; the token in its path is the only copy outside identity's hash.
// Looking at the link changes nothing. Joining is an explicit POST by the
// signed-in account the invitation is for (identity.AcceptTeamInvite uses
// the invitation and adds the membership in one transaction). Someone
// without an account signs up through it: the signup uses the invitation
// and adds the membership in its transaction (ADR 0042), then lands on the
// team's library (/t/{slug}/; / with teams off). An account without team access joins by signing in from the
// invitation (acceptOnSignIn). With [teams] off only the installation
// team's invitations work; others are not found. Join pages are no-store
// with the account pages' same-origin referrer policy (no-referrer would
// make browsers send "Origin: null" on the confirm POST, which the
// same-origin check refuses), and a failure logs the route pattern, never
// the path. The token is carried only by the join paths themselves,
// login's next and the Google flow cookie.

// joinPath is the invitation link's local path.
func joinPath(token string) string { return "/join/" + url.PathEscape(token) }

// joinedPath is where every join lands: m's team library with teams on,
// else the library at /.
func (h *Handler) joinedPath(m identity.Membership) string {
	if h.teamsEnabled() {
		return teamHome(m.Team)
	}
	return "/"
}

// joinLogin is the login page returning to the invitation.
func joinLogin(token string) string { return "/login?next=" + url.QueryEscape(joinPath(token)) }

func (h *Handler) registerJoin(handle func(string, http.HandlerFunc)) {
	handle("GET /join/{token}", h.joinForm)
	handle("POST /join/{token}", h.join)
	handle("GET /join/{token}/signup", h.joinSignupForm)
	handle("POST /join/{token}/signup", h.joinSignup)
	handle("GET /join/done", h.joined)
}

// joinState is which card a join page shows.
type joinState string

const (
	joinSignIn   joinState = "signin"   // signed out: log in or create an account
	joinConfirm  joinState = "confirm"  // the invited account: join or not now
	joinMismatch joinState = "mismatch" // another account: switch account
	joinMember   joinState = "member"   // already in the team with that role
)

type joinPage struct {
	chrome
	Alert string
	State joinState
	// TeamName and Role describe the team and the role the invitation (or,
	// for joinMember, the membership) gives; Email and ExpiresAt are the
	// invitation's. TeamHome is joinMember's way into the team.
	TeamName  string
	Role      identity.TeamRole
	Email     string
	ExpiresAt time.Time
	TeamHome  string
	// SignedInAs is the session user's email when signed in.
	SignedInAs string
	// Ways in while signed out: GoogleURL ("" when not configured),
	// LoginURL, and SignupURL ("" while password signup is off).
	GoogleURL string
	LoginURL  string
	SignupURL string
	// SwitchNext is where switching account returns to: the invitation.
	SwitchNext string
}

// RoleName is the role as a word.
func (p joinPage) RoleName() string {
	if p.Role == identity.TeamAdmin {
		return "Admin"
	}
	return "Member"
}

// RoleWord is the role in a sentence.
func (p joinPage) RoleWord() string { return string(p.Role) }

// LoginVariant is the log in button's variant: Google, when there, holds
// the card's one primary.
func (p joinPage) LoginVariant() string {
	if p.GoogleURL != "" {
		return ""
	}
	return "primary"
}

// RoleText says what the role means.
func (p joinPage) RoleText() string {
	if p.Role == identity.TeamAdmin {
		return "Manages the team’s members, invitations and settings."
	}
	return "Belongs to the team and can leave at any time."
}

// joinInvite loads the usable invitation for token. ok is false when a
// response has been written instead.
func (h *Handler) joinInvite(w http.ResponseWriter, r *http.Request, token string) (identity.TeamInviteView, bool) {
	v, err := h.identity.TeamInviteByToken(r.Context(), token)
	if err != nil {
		h.joinFailed(w, r, token, err)
		return identity.TeamInviteView{}, false
	}
	return v, true
}

// joinFailed answers an invitation that cannot be used: a dormant or
// unknown team is not found; accepted, expired and otherwise invalid invitations say which
// (an accepted one tells a signed-in member they are in), naming no team.
func (h *Handler) joinFailed(w http.ResponseWriter, r *http.Request, token string, err error) {
	ctx := r.Context()
	u, signedIn := authn.User(ctx)
	home, homeText := "/login", "Log in"
	if signedIn {
		home, homeText = "/", "Go to your library"
	}
	switch {
	case errors.Is(err, identity.ErrNotFound), errors.Is(err, identity.ErrTeamsDisabled):
		h.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, identity.ErrTeamInviteUsed):
		if signedIn {
			m, err := h.identity.TeamInviteMembership(ctx, u.ID, token)
			if err == nil {
				h.renderJoinMembership(w, r, http.StatusOK, u, m)
				return
			}
			if !errors.Is(err, identity.ErrNotFound) {
				h.fail(w, r, err)
				return
			}
		}
		h.renderMessage(w, r, http.StatusGone, "Invitation already accepted",
			"This team invitation has already been used to join the team. If that was you, log in with the account that accepted it.", home, homeText)
	case errors.Is(err, identity.ErrTeamInviteExpired):
		h.renderMessage(w, r, http.StatusGone, "Invitation expired",
			"This team invitation has expired. Ask the person who sent it for a new one.", home, homeText)
	case errors.Is(err, identity.ErrInviteInvalid):
		h.renderMessage(w, r, http.StatusGone, "Invitation not valid",
			"This team invitation was cancelled or replaced, or the person who sent it can no longer invite. Ask them for a new one.", home, homeText)
	default:
		h.fail(w, r, err)
	}
}

// renderJoin renders the invitation for the request's visitor: the ways in
// when signed out, else confirm, switch account or already a member.
func (h *Handler) renderJoin(w http.ResponseWriter, r *http.Request, status int, token string, v identity.TeamInviteView, alert string) {
	ctx := r.Context()
	page := joinPage{
		chrome: h.siteChrome("Join "+v.TeamName, "/"), Alert: alert,
		TeamName: v.TeamName, Role: v.Role, Email: v.Email, ExpiresAt: v.ExpiresAt,
	}
	u, signedIn := authn.User(ctx)
	switch {
	case !signedIn:
		page.State = joinSignIn
		page.GoogleURL = h.googleJoinURL(token)
		page.LoginURL = joinLogin(token)
		if h.identity.CurrentSettings().PasswordSignup {
			page.SignupURL = joinPath(token) + "/signup"
		}
	case !v.For(u):
		page.State, page.SignedInAs, page.SwitchNext = joinMismatch, u.Email, joinPath(token)
	default:
		page.State, page.SignedInAs = joinConfirm, u.Email
		m, err := h.identity.MembershipByTeam(ctx, u.ID, v.TeamID)
		switch {
		case err == nil && (m.Role == v.Role || m.IsAdmin()):
			h.renderJoinMembership(w, r, status, u, m)
			return
		case err != nil && !errors.Is(err, identity.ErrNotFound):
			h.fail(w, r, err)
			return
		}
	}
	h.render(w, r, status, "join", page)
}

// renderJoinMembership renders u's membership m: already a member.
func (h *Handler) renderJoinMembership(w http.ResponseWriter, r *http.Request, status int, u identity.User, m identity.Membership) {
	h.render(w, r, status, "join", joinPage{
		chrome: h.siteChrome(m.Team.Name, "/"), State: joinMember,
		TeamName: m.Team.Name, Role: m.Role, SignedInAs: u.Email, TeamHome: h.joinedPath(m),
	})
}

// joinForm shows the invitation. It changes nothing.
func (h *Handler) joinForm(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	v, ok := h.joinInvite(w, r, token)
	if !ok {
		return
	}
	h.renderJoin(w, r, http.StatusOK, token, v, "")
}

// join accepts the invitation for the session user and lands on the
// team's library, away from the token.
func (h *Handler) join(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := r.PathValue("token")
	u, ok := authn.User(ctx)
	if !ok {
		redirect(w, r, joinLogin(token))
		return
	}
	m, err := h.identity.AcceptTeamInvite(ctx, u.ID, token)
	switch {
	case err == nil:
		redirect(w, r, h.joinedPath(m))
		return
	case errors.Is(err, identity.ErrDisabled):
		h.accountDisabled(w, r)
		return
	case errors.Is(err, identity.ErrInviteEmail), errors.Is(err, identity.ErrTeamMember):
		// The page shows switch account or already a member.
		v, ok := h.joinInvite(w, r, token)
		if !ok {
			return
		}
		status := http.StatusForbidden
		if errors.Is(err, identity.ErrTeamMember) {
			status = http.StatusConflict
		}
		h.renderJoin(w, r, status, token, v, "")
	default:
		h.joinFailed(w, r, token, err)
	}
}

// joined sends old /join/done?team= links to the session user's team
// library; anyone outside the team gets not found.
func (h *Handler) joined(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, ok := authn.User(ctx)
	if !ok {
		authn.LoginRedirect(w, r)
		return
	}
	m, err := h.identity.MembershipByTeam(ctx, u.ID, r.URL.Query().Get("team"))
	if _, isVE := errors.AsType[*identity.ValidationError](err); isVE || errors.Is(err, identity.ErrNotFound) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	redirect(w, r, h.joinedPath(m))
}

// googleJoinURL starts Google sign-in (or signup) for the invitation; ""
// when Google sign-in is not configured.
func (h *Handler) googleJoinURL(token string) string {
	if h.google == nil {
		return ""
	}
	return "/auth/google?" + url.Values{"join": {token}}.Encode()
}

// joinSignupPage is the signup card creating an account for the
// invitation's address.
func (h *Handler) joinSignupPage(token string, v identity.TeamInviteView) signupPage {
	p := signupPage{chrome: h.siteChrome("Create your account", "/"), Email: v.Email, Team: v.TeamName, LoginURL: joinLogin(token)}
	p.ways = ways{GoogleURL: h.googleJoinURL(token), PasswordForm: h.identity.CurrentSettings().PasswordSignup}
	return p
}

func (h *Handler) joinSignupForm(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if _, ok := authn.User(r.Context()); ok {
		redirect(w, r, joinPath(token))
		return
	}
	v, ok := h.joinInvite(w, r, token)
	if !ok {
		return
	}
	h.render(w, r, http.StatusOK, "signup", h.joinSignupPage(token, v))
}

// joinSignup creates a password account through the invitation, which
// joins its team, signs it in and lands on its team library.
func (h *Handler) joinSignup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := r.PathValue("token")
	if _, ok := authn.User(ctx); ok {
		redirect(w, r, joinPath(token))
		return
	}
	v, ok := h.joinInvite(w, r, token)
	if !ok {
		return
	}
	in := identity.PasswordSignupInput{
		Email:       r.PostForm.Get("email"),
		DisplayName: r.PostForm.Get("display_name"),
		Password:    r.PostForm.Get("password"),
		TeamInvite:  token,
	}
	u, err := h.onboard.PasswordSignup(ctx, in)
	if err == nil {
		if err := h.signIn(w, r, u.ID); err != nil {
			h.fail(w, r, err)
			return
		}
		h.joinedRedirect(w, r, u, token)
		return
	}
	var errs formErrors
	switch ve, isVE := errors.AsType[*identity.ValidationError](err); {
	case errors.Is(err, identity.ErrPasswordSignupDisabled):
		text := "Signing up with a password is turned off on " + h.site.Name + "."
		if h.google != nil {
			text += " Continue with Google instead."
		}
		h.renderMessage(w, r, http.StatusForbidden, "Password sign-up is off", text, joinPath(token), "Back to your invitation")
		return
	case errors.Is(err, identity.ErrSetupRequired):
		h.notOpenYet(w, r)
		return
	case errors.Is(err, identity.ErrInviteInvalid), errors.Is(err, identity.ErrNotFound):
		h.joinFailed(w, r, token, err)
		return
	case isVE:
		errs = validationErrors(ve, "email", "display_name", "password")
	case errors.Is(err, identity.ErrEmailTaken):
		errs = formErrors{Alert: "An account with this email already exists. Log in to accept the invitation."}
	case errors.Is(err, identity.ErrInviteEmail):
		errs = formErrors{Alert: "This invitation is for a different email address. Sign up with the address it was sent to."}
	default:
		h.fail(w, r, err)
		return
	}
	page := h.joinSignupPage(token, v)
	page.formErrors, page.DisplayName = errs, in.DisplayName
	h.render(w, r, http.StatusUnprocessableEntity, "signup", page)
}

// joinedRedirect lands u, just signed in through the invitation for token,
// on its team's library (/ if the membership is already gone).
func (h *Handler) joinedRedirect(w http.ResponseWriter, r *http.Request, u identity.User, token string) {
	m, err := h.identity.TeamInviteMembership(r.Context(), u.ID, token)
	switch {
	case err == nil:
		redirect(w, r, h.joinedPath(m))
	case errors.Is(err, identity.ErrNotFound):
		redirect(w, r, "/")
	default:
		h.fail(w, r, err)
	}
}

// googleJoin finishes Google sign-in started from an invitation: a linked
// Google account signs in and returns to the invitation to confirm (or,
// without team access, joins through it); otherwise the invitation creates
// a new account for that Google account, which joins the team. The email
// never links an existing account.
func (h *Handler) googleJoin(w http.ResponseWriter, r *http.Request, p identity.GoogleProfile, token, back string) {
	ctx := r.Context()
	u, err := h.identity.GoogleSignIn(ctx, p)
	switch {
	case err == nil:
	case errors.Is(err, identity.ErrNoAccount):
		u, err = h.onboard.Signup(ctx, identity.SignupInput{TeamInvite: token, Google: p})
		switch {
		case errors.Is(err, identity.ErrInviteInvalid), errors.Is(err, identity.ErrNotFound):
			h.joinFailed(w, r, token, err)
			return
		case errors.Is(err, identity.ErrEmailTaken):
			h.renderMessage(w, r, http.StatusConflict, "Account exists",
				"An account with this email already exists. Log in with it to accept the invitation.", joinLogin(token), "Log in")
			return
		case err != nil:
			h.googleSignupFailed(w, r, err, p, back)
			return
		}
		if err := h.signIn(w, r, u.ID); err != nil {
			h.fail(w, r, err)
			return
		}
		h.joinedRedirect(w, r, u, token)
		return
	case errors.Is(err, identity.ErrDisabled):
		h.accountDisabled(w, r)
		return
	case errors.Is(err, identity.ErrNoTeam):
		if nte, ok := errors.AsType[*identity.NoTeamError](err); ok && h.acceptOnSignIn(w, r, nte.User, joinPath(token)) {
			return
		}
		h.noTeam(w, r)
		return
	default:
		h.fail(w, r, err)
		return
	}
	if err := h.signIn(w, r, u.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	redirect(w, r, joinPath(token))
}
