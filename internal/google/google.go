// Package google signs members in with their Google account: the OAuth 2.0
// authorization code flow with PKCE (S256), then the OpenID Connect userinfo
// endpoint for the account's subject, email and name.
//
// The code is exchanged and userinfo fetched server to server over TLS
// directly with Google, so the identity is taken from userinfo instead of
// verifying an ID token's signature. The package knows no arto types;
// account maps a Profile to identity.
package google

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"golang.org/x/oauth2"
)

// Google's endpoints.
const (
	AuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	TokenURL    = "https://oauth2.googleapis.com/token"
	UserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
)

const (
	// timeout bounds the token exchange and userinfo request together.
	timeout = 10 * time.Second
	// maxUserInfo caps the userinfo body; a real one is well under 2 KiB.
	maxUserInfo = 64 << 10
)

// Profile is the Google account that signed in, as Google reports it.
// Subject is the stable account id; Email may change over time.
type Profile struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
}

// Config configures a Client. ClientID, ClientSecret and RedirectURL are
// required; the endpoint URLs and HTTPClient default to Google's and a
// client with a timeout (tests point them at a fake server).
type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	AuthURL      string
	TokenURL     string
	UserInfoURL  string
	HTTPClient   *http.Client
}

// Client runs the sign-in flow. It is safe for concurrent use.
type Client struct {
	oauth    *oauth2.Config
	userInfo string
	http     *http.Client
}

// New returns a Client for cfg.
func New(cfg Config) *Client {
	if cfg.AuthURL == "" {
		cfg.AuthURL = AuthURL
	}
	if cfg.TokenURL == "" {
		cfg.TokenURL = TokenURL
	}
	if cfg.UserInfoURL == "" {
		cfg.UserInfoURL = UserInfoURL
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: timeout}
	}
	return &Client{
		oauth: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Scopes:       []string{"openid", "email", "profile"},
			Endpoint: oauth2.Endpoint{
				AuthURL: cfg.AuthURL, TokenURL: cfg.TokenURL, AuthStyle: oauth2.AuthStyleInParams,
			},
		},
		userInfo: cfg.UserInfoURL,
		http:     cfg.HTTPClient,
	}
}

// NewVerifier returns a random PKCE code verifier.
func NewVerifier() string { return oauth2.GenerateVerifier() }

// AuthCodeURL is where to send the browser: Google's consent page for this
// client, bound to state and to verifier's S256 challenge. Google asks which
// account to use every time.
func (c *Client) AuthCodeURL(state, verifier string) string {
	return c.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("prompt", "select_account"))
}

// Exchange trades the callback's code (with the verifier it was started
// with) for an access token and returns the account's profile.
func (c *Client) Exchange(ctx context.Context, code, verifier string) (Profile, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.http)
	tok, err := c.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Profile{}, fmt.Errorf("google: exchange code: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.userInfo, nil)
	if err != nil {
		return Profile{}, fmt.Errorf("google: userinfo request: %w", err)
	}
	tok.SetAuthHeader(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return Profile{}, fmt.Errorf("google: userinfo: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Profile{}, fmt.Errorf("google: userinfo: status %d", resp.StatusCode)
	}
	var info struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxUserInfo)).Decode(&info); err != nil {
		return Profile{}, fmt.Errorf("google: decode userinfo: %w", err)
	}
	if info.Sub == "" {
		return Profile{}, errors.New("google: userinfo has no subject")
	}
	return Profile{Subject: info.Sub, Email: info.Email, EmailVerified: info.EmailVerified, Name: info.Name}, nil
}
