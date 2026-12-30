package account

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/google"
	"github.com/flexdinesh/arto/internal/identity"
)

// Generic messages; password sign-in never says which of email or password
// was wrong.
const (
	msgBadCredentials = "Email or password is incorrect."
	msgDisabled       = "This account is disabled."
	msgEmailTaken     = "An account with this email already exists."
	msgNoTeam         = "This account has no team access. Ask a team admin for an invitation."
)

// throttled describes a *identity.ThrottleError and sets Retry-After.
func throttled(w http.ResponseWriter, te *identity.ThrottleError) string {
	secs := int((te.RetryAfter + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.Itoa(max(secs, 1)))
	mins := max(int((te.RetryAfter+time.Minute-1)/time.Minute), 1)
	unit := "minutes"
	if mins == 1 {
		unit = "minute"
	}
	return fmt.Sprintf("Too many attempts. Try again in %d %s.", mins, unit)
}

// signIn starts a session for userID and sets its cookie, ending the
// session the request arrived with (if any) first.
func (h *Handler) signIn(w http.ResponseWriter, r *http.Request, userID string) error {
	ctx := r.Context()
	if old := authn.SessionToken(ctx); old != "" {
		if err := h.identity.EndSession(ctx, old); err != nil {
			return err
		}
	}
	s, err := h.identity.StartSession(ctx, userID, r.UserAgent())
	if err != nil {
		return err
	}
	h.auth.SetSession(w, s)
	return nil
}

// notOpenYet answers a signup before the site's first account exists.
func (h *Handler) notOpenYet(w http.ResponseWriter, r *http.Request) {
	h.renderMessage(w, r, http.StatusConflict, "Not open yet",
		"Sign-ups aren’t open yet. Try again later.", "", "")
}

func (h *Handler) inviteInvalid(w http.ResponseWriter, r *http.Request, missing bool) {
	if missing {
		h.renderMessage(w, r, http.StatusForbidden, "Invite required",
			"Accounts on "+h.site.Name+" are by invitation only. Ask a team admin for an invitation link.", "/login", "Log in")
		return
	}
	h.renderMessage(w, r, http.StatusForbidden, "Invite link not valid",
		"This invite link has already been used, has expired or was revoked. Ask the person who sent it for a new one.", "/login", "Log in")
}

// googleURL is where a Google button starts the sign-in, carrying next
// through it; "" when Google sign-in is not configured.
func (h *Handler) googleURL(next string) string {
	if h.google == nil {
		return ""
	}
	if next == "" {
		return "/auth/google"
	}
	return "/auth/google?" + url.Values{"next": {next}}.Encode()
}

// ways is how an auth card lets someone in: GoogleURL starts Google sign-in
// ("" when it is not configured) and PasswordForm shows the email and
// password form (always to log in; to sign up while identity's
// PasswordSignup setting is on, which identity still enforces).
type ways struct {
	GoogleURL    string
	PasswordForm bool
}

// FormVariant is the password form button's variant: Google, the
// established way in, holds the card's one primary when it is there.
func (w ways) FormVariant() string {
	if w.GoogleURL != "" {
		return ""
	}
	return "primary"
}

// None reports that the card has no way in at all.
func (w ways) None() bool { return w.GoogleURL == "" && !w.PasswordForm }

func (h *Handler) loginWays(next string) ways {
	return ways{GoogleURL: h.googleURL(next), PasswordForm: true}
}

// signupPage is the signup card of a team invitation (join.go).
type signupPage struct {
	chrome
	formErrors
	ways
	// Email is the invitation's address.
	Email       string
	DisplayName string
	// Team names the team whose invitation admits this signup; LoginURL
	// returns to the invitation.
	Team     string
	LoginURL string
}

// signupForm is the old signup route: accounts are by invitation only, so
// an old invite link goes to its team invitation (migration 0011 kept its
// token) and anything else says an invitation is required.
func (h *Handler) signupForm(w http.ResponseWriter, r *http.Request) {
	if _, ok := authn.User(r.Context()); ok {
		redirect(w, r, "/")
		return
	}
	need, err := h.identity.NeedsSetup(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if need {
		h.notOpenYet(w, r)
		return
	}
	if token := r.URL.Query().Get("invite"); token != "" {
		redirect(w, r, joinPath(token))
		return
	}
	h.inviteInvalid(w, r, true)
}

type loginPage struct {
	chrome
	ways
	Alert string
	Email string
	Next  string
}

func (h *Handler) loginPage(next string) loginPage {
	return loginPage{chrome: h.siteChrome("Log in", "/login"), ways: h.loginWays(next), Next: next}
}

// loginForm offers Google and the email and password form: anyone with a
// password signs in with it, whether or not password signup is on.
func (h *Handler) loginForm(w http.ResponseWriter, r *http.Request) {
	next := r.URL.Query().Get("next")
	if _, ok := authn.User(r.Context()); ok {
		redirect(w, r, authn.SafeNext(next))
		return
	}
	h.render(w, r, http.StatusOK, "login", h.loginPage(next))
}

// login is the password sign-in.
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	email, next := r.PostForm.Get("email"), r.PostForm.Get("next")
	var u identity.User
	err := h.identity.AllowClient(r.Context(), identity.ClientSignIn, h.auth.ClientAddr(r))
	if err == nil {
		u, err = h.identity.Login(r.Context(), email, r.PostForm.Get("password"))
	}
	if err == nil {
		if err := h.signIn(w, r, u.ID); err != nil {
			h.fail(w, r, err)
			return
		}
		redirect(w, r, authn.SafeNext(next))
		return
	}
	if nte, ok := errors.AsType[*identity.NoTeamError](err); ok && h.acceptOnSignIn(w, r, nte.User, next) {
		return
	}
	page := h.loginPage(next)
	page.Email = email
	switch te, isTE := errors.AsType[*identity.ThrottleError](err); {
	case isTE:
		page.Alert = throttled(w, te)
		h.render(w, r, http.StatusTooManyRequests, "login", page)
	case errors.Is(err, identity.ErrDisabled):
		page.Alert = msgDisabled
		h.render(w, r, http.StatusForbidden, "login", page)
	case errors.Is(err, identity.ErrNoTeam):
		page.Alert = msgNoTeam
		h.render(w, r, http.StatusForbidden, "login", page)
	case errors.Is(err, identity.ErrInvalidCredentials):
		page.Alert = msgBadCredentials
		h.render(w, r, http.StatusUnauthorized, "login", page)
	default:
		h.fail(w, r, err)
	}
}

// acceptOnSignIn lets an account without team access in through the team
// invitation it is following: when next is exactly an invitation link
// (/join/{token}), it accepts the invitation for u, whose credentials were
// verified, signs u in and lands on its team library. It reports whether it
// answered; any failure leaves the caller to refuse the sign-in.
// AcceptTeamInvite rechecks that u is enabled and the invitation is theirs.
func (h *Handler) acceptOnSignIn(w http.ResponseWriter, r *http.Request, u identity.User, next string) bool {
	token, ok := joinToken(next)
	if !ok {
		return false
	}
	m, err := h.identity.AcceptTeamInvite(r.Context(), u.ID, token)
	if err != nil {
		return false
	}
	if err := h.signIn(w, r, u.ID); err != nil {
		h.fail(w, r, err)
		return true
	}
	redirect(w, r, h.joinedPath(m))
	return true
}

// joinToken is the invitation token of next when it is exactly one
// invitation link.
func joinToken(next string) (string, bool) {
	rest, ok := strings.CutPrefix(next, "/join/")
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	token, err := url.PathUnescape(rest)
	if err != nil || token == "" || strings.Contains(token, "/") {
		return "", false
	}
	return token, true
}

// googleFlow is what the browser carries between /auth/google and the
// callback, in a short-lived HttpOnly cookie: the state the callback must
// echo, the PKCE verifier, and where to go after (next, or Join for a team
// invitation). Fields of older flows are ignored.
type googleFlow struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
	Next     string `json:"n,omitempty"`
	Join     string `json:"j,omitempty"`
}

const (
	googleFlowTTL = 10 * time.Minute
	// maxNextLen keeps the flow cookie well under browser limits; a longer
	// next is dropped (the user lands on the home page). An app's whole
	// authorization request fits.
	maxNextLen = 2560
)

func (h *Handler) googleFlowCookie() string {
	return h.auth.CookieName("google")
}

func (h *Handler) setGoogleFlow(w http.ResponseWriter, f googleFlow, maxAge int) {
	var value string
	if maxAge > 0 {
		b, _ := json.Marshal(f) // a struct of strings always marshals
		value = base64.RawURLEncoding.EncodeToString(b)
	}
	http.SetCookie(w, &http.Cookie{
		Name: h.googleFlowCookie(), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: h.site.Secure(), SameSite: http.SameSiteLaxMode,
	})
}

// takeGoogleFlow reads and clears the flow cookie; ok is false when it is
// missing or malformed.
func (h *Handler) takeGoogleFlow(w http.ResponseWriter, r *http.Request) (googleFlow, bool) {
	c, err := r.Cookie(h.googleFlowCookie())
	if err != nil {
		return googleFlow{}, false
	}
	h.setGoogleFlow(w, googleFlow{}, -1)
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return googleFlow{}, false
	}
	var f googleFlow
	if err := json.Unmarshal(b, &f); err != nil || f.State == "" || f.Verifier == "" {
		return googleFlow{}, false
	}
	return f, true
}

func (h *Handler) googleUnavailable(w http.ResponseWriter, r *http.Request) {
	h.renderMessage(w, r, http.StatusServiceUnavailable, "Google sign-in unavailable",
		"Google sign-in isn’t configured on this server yet.", "/login", "Back")
}

// googleStart sends the browser to Google with a fresh state and PKCE
// verifier, remembering them (and next or the team invitation) in the flow
// cookie.
func (h *Handler) googleStart(w http.ResponseWriter, r *http.Request) {
	if h.google == nil {
		h.googleUnavailable(w, r)
		return
	}
	q := r.URL.Query()
	f := googleFlow{State: identity.NewToken(), Verifier: google.NewVerifier(), Join: q.Get("join")}
	if next := q.Get("next"); len(next) <= maxNextLen {
		f.Next = next
	}
	h.setGoogleFlow(w, f, int(googleFlowTTL/time.Second))
	redirect(w, r, h.google.AuthCodeURL(f.State, f.Verifier))
}

// googleCallback finishes the flow Google redirected back from: it checks
// the state against the flow cookie, exchanges the code, then follows the
// team invitation the flow carried or signs in the account linked to the
// Google account.
func (h *Handler) googleCallback(w http.ResponseWriter, r *http.Request) {
	if h.google == nil {
		h.googleUnavailable(w, r)
		return
	}
	q := r.URL.Query()
	f, ok := h.takeGoogleFlow(w, r)
	if !ok || subtle.ConstantTimeCompare([]byte(f.State), []byte(q.Get("state"))) != 1 {
		h.renderMessage(w, r, http.StatusBadRequest, "Sign-in expired",
			"This sign-in didn’t start here or took too long. Start again.", "/login", "Log in")
		return
	}
	back, backText := "/login", "Log in"
	if f.Join != "" {
		back, backText = joinPath(f.Join), "Back to your invitation"
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		h.renderMessage(w, r, http.StatusBadRequest, "Google sign-in cancelled",
			"Google didn’t sign you in. Try again when you’re ready.", back, backText)
		return
	}
	p, err := h.google.Exchange(r.Context(), q.Get("code"), f.Verifier)
	if err != nil {
		h.logger.WarnContext(r.Context(), "google sign-in failed", "err", err)
		h.renderMessage(w, r, http.StatusBadGateway, "Couldn’t sign in with Google",
			"Google didn’t confirm the sign-in. Try again in a moment.", back, backText)
		return
	}
	profile := identity.GoogleProfile(p)
	if f.Join != "" {
		h.googleJoin(w, r, profile, f.Join, back)
		return
	}
	h.googleSignIn(w, r, profile, f.Next)
}

// googleSignupFailed answers a Google signup through a team invitation that
// failed with err; back is the page the signup started from.
func (h *Handler) googleSignupFailed(w http.ResponseWriter, r *http.Request, err error, p identity.GoogleProfile, back string) {
	_, isVE := errors.AsType[*identity.ValidationError](err)
	switch {
	case errors.Is(err, identity.ErrInviteEmail):
		h.renderMessage(w, r, http.StatusForbidden, "Wrong Google account",
			"This invite is for a different email address than "+p.Email+". Continue with the Google account the invite was sent to.", back, "Try again")
	case errors.Is(err, identity.ErrEmailUnverified):
		h.renderMessage(w, r, http.StatusForbidden, "Email not verified",
			"Google hasn’t verified the email address of this Google account, so it can’t be used to create an account.", back, "Try again")
	case errors.Is(err, identity.ErrGoogleLinked):
		h.renderMessage(w, r, http.StatusConflict, "You already have an account",
			"This Google account already has a "+h.site.Name+" account. Log in with it instead.", "/login", "Log in")
	case errors.Is(err, identity.ErrEmailTaken):
		h.renderMessage(w, r, http.StatusConflict, "Account exists", msgEmailTaken, "/login", "Log in")
	case errors.Is(err, identity.ErrInviteInvalid):
		h.inviteInvalid(w, r, false)
	case errors.Is(err, identity.ErrInviteRequired):
		h.inviteInvalid(w, r, true)
	case errors.Is(err, identity.ErrSetupRequired):
		h.notOpenYet(w, r)
	case isVE:
		h.renderMessage(w, r, http.StatusBadRequest, "Couldn’t create your account",
			"Google didn’t share a usable email address for this account.", back, "Try again")
	default:
		h.fail(w, r, err)
	}
}

func (h *Handler) googleSignIn(w http.ResponseWriter, r *http.Request, p identity.GoogleProfile, next string) {
	u, err := h.identity.GoogleSignIn(r.Context(), p)
	switch {
	case err == nil:
		if err := h.signIn(w, r, u.ID); err != nil {
			h.fail(w, r, err)
			return
		}
		redirect(w, r, authn.SafeNext(next))
	case errors.Is(err, identity.ErrNoAccount):
		h.renderMessage(w, r, http.StatusForbidden, "No account",
			"There’s no "+h.site.Name+" account for this Google account ("+p.Email+"). Accounts are by invitation only.", "/login", "Back")
	case errors.Is(err, identity.ErrDisabled):
		h.accountDisabled(w, r)
	case errors.Is(err, identity.ErrNoTeam):
		if nte, ok := errors.AsType[*identity.NoTeamError](err); ok && h.acceptOnSignIn(w, r, nte.User, next) {
			return
		}
		h.noTeam(w, r)
	default:
		h.fail(w, r, err)
	}
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.identity.EndSession(r.Context(), authn.SessionToken(r.Context())); err != nil {
		h.fail(w, r, err)
		return
	}
	h.auth.ClearSession(w)
	// Switching account returns to the page it started from.
	target := "/login"
	if next := authn.SafeNext(r.PostForm.Get("next")); next != "/" {
		target += "?next=" + url.QueryEscape(next)
	}
	redirect(w, r, target)
}

// noTeam answers a sign-in by an account without team access.
func (h *Handler) noTeam(w http.ResponseWriter, r *http.Request) {
	h.renderMessage(w, r, http.StatusForbidden, "No team access", msgNoTeam, "/login", "Back")
}

func (h *Handler) accountDisabled(w http.ResponseWriter, r *http.Request) {
	h.renderMessage(w, r, http.StatusForbidden, "Account disabled",
		msgDisabled+" Ask the person who runs "+h.site.Name+" to enable it.", "/", "Home")
}
