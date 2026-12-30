package oauthserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const metadataBodyLimit = 64 << 10

// ClientMetadata is the supported subset of OAuth client metadata. Empty grant,
// response, and authentication fields mean authorization_code, code, and none.
// Registration callers must return the authentication default explicitly: OAuth
// dynamic registration otherwise defines an omitted method as client_secret_basic.
type ClientMetadata struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types,omitempty"`
	ResponseTypes           []string `json:"response_types,omitempty"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
}

// ValidateClientMetadata checks DCR metadata when source is empty, and CIMD
// metadata otherwise. A CIMD source must exactly equal the returned client_id.
// It does not mutate metadata or perform DNS lookups.
func ValidateClientMetadata(meta ClientMetadata, source string) error {
	if source != "" {
		if _, err := metadataURL(source); err != nil {
			return err
		}
		if meta.ClientID != source {
			return errors.New("metadata client_id must exactly match its source URL")
		}
	}
	if strings.TrimSpace(meta.ClientName) == "" || strings.ContainsFunc(meta.ClientName, unicode.IsControl) {
		return errors.New("client_name must be nonempty and contain no control characters")
	}
	if len(meta.RedirectURIs) == 0 {
		return errors.New("redirect_uris must contain at least one callback URL")
	}
	for _, raw := range meta.RedirectURIs {
		if _, err := oauthRedirectURL(raw); err != nil {
			return fmt.Errorf("invalid redirect_uri: %w", err)
		}
	}
	for _, grant := range meta.GrantTypes {
		if grant != "authorization_code" && grant != "refresh_token" {
			return errors.New("grant_types supports only authorization_code and refresh_token")
		}
	}
	for _, response := range meta.ResponseTypes {
		if response != "code" {
			return errors.New("response_types supports only code")
		}
	}
	switch meta.TokenEndpointAuthMethod {
	case "", "none":
	case "client_secret_basic", "client_secret_post":
		if source != "" {
			return errors.New("CIMD clients must use token_endpoint_auth_method none")
		}
	default:
		return errors.New("unsupported token_endpoint_auth_method")
	}
	return nil
}

// OAuthRedirectURI matches valid callbacks exactly, except for the port of HTTP
// native loopback callbacks. Neither URL is resolved or fetched.
func OAuthRedirectURI(registered, requested string) bool {
	base, err := oauthRedirectURL(registered)
	if err != nil {
		return false
	}
	actual, err := oauthRedirectURL(requested)
	if err != nil {
		return false
	}
	if registered == requested {
		return true
	}
	if base.Scheme != "http" || actual.Scheme != "http" {
		return false
	}
	return redirectWithoutPort(registered, base) == redirectWithoutPort(requested, actual)
}

func redirectWithoutPort(raw string, u *url.URL) string {
	start := strings.Index(raw, "://") + 3
	end := strings.IndexAny(raw[start:], "/?")
	if end < 0 {
		end = len(raw)
	} else {
		end += start
	}
	return raw[:start] + u.Hostname() + raw[end:]
}

func oauthRedirectURL(raw string) (*url.URL, error) {
	u, err := strictOAuthURL(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !nativeLoopbackHost(u.Hostname())) {
		return nil, errors.New("callbacks require HTTPS or HTTP localhost, 127.0.0.1, or [::1]")
	}
	return u, nil
}

func nativeLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func metadataURL(raw string) (*url.URL, error) {
	u, err := strictOAuthURL(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid metadata URL: %w", err)
	}
	if u.Scheme != "https" || u.Path == "" {
		return nil, errors.New("metadata client_id must be HTTPS with a path")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !publicMetadataIP(ip) {
		return nil, errors.New("metadata URL must use a public IP address")
	}
	return u, nil
}

func strictOAuthURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("malformed URL")
	}
	if u.Opaque != "" || u.Host == "" || u.User != nil || strings.Contains(raw, "#") ||
		strings.ContainsAny(raw, "\\*\r\n\t ") || !oauthURLHost(u.Hostname()) {
		return nil, errors.New("URL must have a valid host and no userinfo, wildcard, whitespace, or fragment")
	}
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !ip.Is6() {
			return nil, errors.New("URL brackets require an IPv6 address")
		}
	} else if strings.Contains(u.Hostname(), ":") {
		return nil, errors.New("IPv6 URL addresses require brackets")
	}
	if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("URL port must be between 1 and 65535")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("URL port must be between 1 and 65535")
		}
	}
	return u, nil
}

func oauthURLHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == "" && !ip.Is4In6()
	}
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if c != '-' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
				return false
			}
		}
	}
	return true
}

// FetchClientMetadata retrieves and validates an HTTPS client metadata document.
// It never uses an environment proxy, follows redirects, or dials a hostname:
// each connection resolves once, rejects every nonpublic answer, then dials an
// approved literal IP. TLS still verifies the original URL hostname.
func FetchClientMetadata(ctx context.Context, source string) (ClientMetadata, time.Duration, error) {
	if _, err := metadataURL(source); err != nil {
		return ClientMetadata{}, 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            dialMetadata,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		DisableKeepAlives:      true,
		DisableCompression:     true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("metadata redirects are forbidden")
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return ClientMetadata{}, 0, fmt.Errorf("create metadata request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return ClientMetadata{}, 0, fmt.Errorf("fetch metadata: %w", err)
	}
	defer resp.Body.Close()
	return decodeClientMetadata(resp, source)
}

func dialMetadata(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("metadata address: %w", err)
	}
	var ips []netip.Addr
	ip, parseErr := netip.ParseAddr(host)
	if parseErr == nil {
		ips = []netip.Addr{ip}
	} else {
		// Go's DNS resolver retains the distinction between A records and mapped
		// IPv6 AAAA records, allowing the latter to remain forbidden.
		resolver := &net.Resolver{PreferGo: true}
		ips, err = resolver.LookupNetIP(ctx, "ip", host)
	}
	if err != nil {
		return nil, fmt.Errorf("resolve metadata host: %w", err)
	}
	if len(ips) == 0 {
		return nil, errors.New("metadata host has no IP addresses")
	}
	for _, ip := range ips {
		if !publicMetadataIP(ip) {
			return nil, errors.New("metadata host resolves to a forbidden IP address")
		}
	}
	dialer := &net.Dialer{}
	var dialErr error
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		dialErr = err
	}
	return nil, fmt.Errorf("dial metadata host: %w", dialErr)
}

var metadataReservedNetworks = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicMetadataIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	// Restrict IPv6 to its current global-unicast allocation. This also excludes
	// translation prefixes that could tunnel to forbidden IPv4 destinations.
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, prefix := range metadataReservedNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func decodeClientMetadata(resp *http.Response, source string) (ClientMetadata, time.Duration, error) {
	if resp.StatusCode != http.StatusOK {
		return ClientMetadata{}, 0, fmt.Errorf("metadata response status must be 200, got %d", resp.StatusCode)
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return ClientMetadata{}, 0, errors.New("metadata response must use application/json")
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		return ClientMetadata{}, 0, errors.New("metadata response must not be compressed")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, metadataBodyLimit+1))
	if err != nil {
		return ClientMetadata{}, 0, fmt.Errorf("read metadata response: %w", err)
	}
	if len(data) > metadataBodyLimit {
		return ClientMetadata{}, 0, errors.New("metadata response exceeds 64 KiB")
	}
	var meta ClientMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return ClientMetadata{}, 0, fmt.Errorf("decode metadata response: %w", err)
	}
	if err := ValidateClientMetadata(meta, source); err != nil {
		return ClientMetadata{}, 0, err
	}
	return meta, metadataCacheTTL(resp.Header), nil
}

func metadataCacheTTL(header http.Header) time.Duration {
	var maxAge int64
	found := false
	for _, field := range header.Values("Cache-Control") {
		for _, directive := range strings.Split(field, ",") {
			name, value, hasValue := strings.Cut(strings.TrimSpace(directive), "=")
			switch strings.ToLower(strings.TrimSpace(name)) {
			case "no-store", "no-cache":
				return 0
			case "max-age":
				if found || !hasValue {
					return 0
				}
				seconds, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(value), "\""), 10, 64)
				if err != nil || seconds < 0 {
					return 0
				}
				maxAge, found = seconds, true
			}
		}
	}
	if !found {
		return 0
	}
	if age := header.Get("Age"); age != "" {
		seconds, err := strconv.ParseInt(age, 10, 64)
		if err != nil || seconds < 0 || seconds >= maxAge {
			return 0
		}
		maxAge -= seconds
	}
	if maxAge > 3600 {
		maxAge = 3600
	}
	return time.Duration(maxAge) * time.Second
}
