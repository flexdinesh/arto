package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/mcpserver"
	"golang.org/x/oauth2"
)

const hostedAuthUsage = `Hosted agent sign-in:
  arto auth login --url https://HOST
  arto auth logout --url https://HOST
`

func runHostedAuth(ctx context.Context, args []string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(os.Stderr, hostedAuthUsage)
		return 0
	}
	action := args[0]
	if action != "login" && action != "logout" {
		fmt.Fprint(os.Stderr, hostedAuthUsage)
		return 2
	}
	flags := flag.NewFlagSet(identity+" auth "+action, flag.ContinueOnError)
	address := flags.String("url", "", "hosted Arto origin (required)")
	if code, done := parseCommand(flags, args[1:]); done {
		return code
	}
	origin, err := hostedOrigin(*address)
	if err != nil {
		fmt.Fprintln(os.Stderr, identity+":", err)
		return 2
	}
	if action == "login" {
		return agentExit(loginHosted(ctx, origin, os.Stderr))
	}
	return agentExit(logoutHosted(ctx, origin))
}

func hostedOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" ||
		u.Fragment != "" || strings.Contains(raw, "#") || u.RawPath != "" || u.Path != "" && u.Path != "/" ||
		u.Scheme != "https" && (u.Scheme != "http" || !hostedLoopback(u.Hostname())) {
		return "", errors.New("--url requires an HTTPS Arto origin such as https://arto.example.com (HTTP is allowed on loopback)")
	}
	return u.Scheme + "://" + u.Host, nil
}

func hostedLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

func hostedEndpoint(origin, raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme+"://"+u.Host == origin && u.User == nil && u.Path != "" &&
		!u.ForceQuery && u.RawQuery == "" && !strings.Contains(raw, "#")
}

func hostedHTTP() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type hostedBearer struct {
	endpoint string
	token    *oauth2.Token
}

func (b hostedBearer) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != b.endpoint {
		return nil, errors.New("unexpected hosted MCP endpoint")
	}
	req = req.Clone(req.Context())
	b.token.SetAuthHeader(req)
	return http.DefaultTransport.RoundTrip(req)
}

func withHostedAgent(ctx context.Context, origin string, run func(*mcpserver.AgentClient) error) error {
	var token *oauth2.Token
	err := withHostedSession(ctx, origin, false, func(file hostedSessionFile) error {
		session, err := file.read()
		if err != nil {
			return err
		}
		token = session.Token
		if time.Until(token.Expiry) > 30*time.Second {
			return nil
		}
		token, err = refreshHosted(ctx, file, session)
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("sign in with %s auth login --url %s", identity, origin)
	}
	if err != nil {
		return fmt.Errorf("hosted Arto at %s: %w", origin, err)
	}
	endpoint := origin + "/mcp"
	httpClient := hostedHTTP()
	httpClient.Transport = hostedBearer{endpoint: endpoint, token: token}
	client, err := mcpserver.ConnectHosted(ctx, httpClient, endpoint, version)
	if err != nil {
		return fmt.Errorf("connect to hosted Arto at %s: %w; if access was revoked, sign out and sign in again", origin, err)
	}
	defer client.Close()
	return run(client)
}

func usableHostedToken(token *oauth2.Token) bool {
	return token != nil && strings.EqualFold(token.TokenType, "bearer") &&
		token.AccessToken != "" && token.RefreshToken != "" && !token.Expiry.IsZero()
}

func (s hostedSession) oauthConfig() oauth2.Config {
	return oauth2.Config{ClientID: s.ClientID, Endpoint: oauth2.Endpoint{
		TokenURL: s.TokenURL, AuthStyle: oauth2.AuthStyleInParams,
	}}
}

func refreshHosted(ctx context.Context, file hostedSessionFile, session hostedSession) (*oauth2.Token, error) {
	// Persist removal before sending the request. If the process dies during
	// exchange, replaying the old refresh token would revoke the connection.
	if err := file.remove(); err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, hostedHTTP())
	cfg := session.oauthConfig()
	next, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: session.Token.RefreshToken}).Token()
	if err != nil || !usableHostedToken(next) || next.RefreshToken == session.Token.RefreshToken {
		return nil, fmt.Errorf("could not renew OAuth access; run %s auth login --url %s", identity, session.Origin)
	}
	session.Token = next
	if err := file.save(session); err != nil {
		return nil, err
	}
	return next, nil
}
