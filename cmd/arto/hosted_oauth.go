package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

type hostedMetadata struct {
	Issuer    string `json:"issuer"`
	Authorize string `json:"authorization_endpoint"`
	Register  string `json:"registration_endpoint"`
	Token     string `json:"token_endpoint"`
	Revoke    string `json:"revocation_endpoint"`
}

func loginHosted(ctx context.Context, origin string, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return withHostedSession(ctx, origin, true, func(file hostedSessionFile) error {
		if _, err := file.read(); err == nil {
			return fmt.Errorf("already signed in to %s; run %s auth logout --url %s before signing in again (sign out first to switch team)", origin, identity, origin)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		client := hostedHTTP()
		metadata, err := discoverHosted(ctx, client, origin)
		if err != nil {
			return err
		}
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return err
		}
		defer listener.Close()
		redirect := "http://" + listener.Addr().String() + "/callback"
		clientID, err := registerHosted(ctx, client, metadata.Register, redirect)
		if err != nil {
			return err
		}
		session := hostedSession{Origin: origin, ClientID: clientID, TokenURL: metadata.Token, RevokeURL: metadata.Revoke}
		cfg := session.oauthConfig()
		cfg.Endpoint.AuthURL = metadata.Authorize
		cfg.RedirectURL = redirect
		cfg.Scopes = []string{"mcp", "offline_access"}

		state, verifier := rand.Text(), oauth2.GenerateVerifier()
		authorize := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("resource", origin+"/mcp"))
		code, err := waitHostedCallback(ctx, listener, state, authorize, out)
		if err != nil {
			return err
		}
		oauthCtx := context.WithValue(ctx, oauth2.HTTPClient, client)
		token, err := cfg.Exchange(oauthCtx, code, oauth2.VerifierOption(verifier), oauth2.SetAuthURLParam("resource", origin+"/mcp"))
		if err != nil || !usableHostedToken(token) {
			return errors.New("could not exchange the authorization code for Arto OAuth access")
		}
		session.Token = token
		if err := file.save(session); err != nil {
			return err
		}
		// With teams on, the token response names the connection's team.
		name, _ := token.Extra("arto_team_name").(string)
		slug, _ := token.Extra("arto_team_slug").(string)
		if name != "" && slug != "" {
			_, err = fmt.Fprintf(out, "Signed in to %s in team %s (%s). To use another team, run %s auth logout --url %s and sign in again.\n",
				origin, name, slug, identity, origin)
			return err
		}
		_, err = fmt.Fprintf(out, "Signed in to %s.\n", origin)
		return err
	})
}

func discoverHosted(ctx context.Context, client *http.Client, origin string) (hostedMetadata, error) {
	var resource struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}
	if err := hostedJSONRequest(ctx, client, http.MethodGet, origin+"/.well-known/oauth-protected-resource/mcp", nil, &resource); err != nil {
		return hostedMetadata{}, fmt.Errorf("discover hosted MCP resource: %w", err)
	}
	if resource.Resource != origin+"/mcp" || len(resource.Servers) != 1 || resource.Servers[0] != origin {
		return hostedMetadata{}, errors.New("use the deployed Arto instance's canonical base URL for OAuth")
	}
	var metadata hostedMetadata
	if err := hostedJSONRequest(ctx, client, http.MethodGet, origin+"/.well-known/oauth-authorization-server", nil, &metadata); err != nil {
		return hostedMetadata{}, fmt.Errorf("discover hosted OAuth server: %w", err)
	}
	if metadata.Issuer != origin || !hostedEndpoint(origin, metadata.Authorize) || !hostedEndpoint(origin, metadata.Register) ||
		!hostedEndpoint(origin, metadata.Token) || !hostedEndpoint(origin, metadata.Revoke) {
		return hostedMetadata{}, errors.New("hosted OAuth endpoints must use the selected origin")
	}
	return metadata, nil
}

func registerHosted(ctx context.Context, client *http.Client, endpoint, redirect string) (string, error) {
	body, err := json.Marshal(struct {
		Name         string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
		Grants       []string `json:"grant_types"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}{"Arto CLI", []string{redirect}, []string{"authorization_code", "refresh_token"}, "none"})
	if err != nil {
		return "", err
	}
	var registered struct {
		ID         string `json:"client_id"`
		AuthMethod string `json:"token_endpoint_auth_method"`
	}
	if err := hostedJSONRequest(ctx, client, http.MethodPost, endpoint, body, &registered); err != nil {
		return "", fmt.Errorf("register Arto CLI: %w", err)
	}
	if registered.ID == "" || registered.AuthMethod != "none" {
		return "", errors.New("hosted OAuth server did not register a public client")
	}
	return registered.ID, nil
}

func hostedJSONRequest(ctx context.Context, client *http.Client, method, endpoint string, body []byte, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return readHostedJSON(res.Body, result)
}

func waitHostedCallback(ctx context.Context, listener net.Listener, state, authorize string, out io.Writer) (string, error) {
	result := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		if r.Host != listener.Addr().String() || len(q["state"]) != 1 ||
			subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid Arto callback", http.StatusBadRequest)
			return
		}
		code := q.Get("code")
		if len(q["code"]) > 1 || (code == "") == (q.Get("error") == "") {
			http.Error(w, "Invalid Arto callback", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "Return to the terminal to see your Arto sign-in result.")
		if flush, ok := w.(http.Flusher); ok {
			flush.Flush()
		}
		select {
		case result <- code:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	defer server.Close()
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	if _, err := fmt.Fprintf(out, "Open this URL in your browser to sign in:\n%s\n", authorize); err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		return "", fmt.Errorf("waiting for browser approval: %w", ctx.Err())
	case err := <-serveErr:
		return "", err
	case code := <-result:
		if code == "" {
			return "", errors.New("authorization was declined or failed")
		}
		return code, nil
	}
}

func logoutHosted(ctx context.Context, origin string) error {
	err := withHostedSession(ctx, origin, false, func(file hostedSessionFile) error {
		session, err := file.read()
		if err != nil {
			return err
		}
		form := url.Values{"client_id": {session.ClientID}, "token": {session.Token.RefreshToken}, "token_type_hint": {"refresh_token"}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, session.RevokeURL, strings.NewReader(form.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := hostedHTTP().Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("could not revoke hosted OAuth connection: HTTP %d", res.StatusCode)
		}
		return file.remove()
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
