package oauthserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func metadataFixture() ClientMetadata {
	return ClientMetadata{
		ClientID:     "https://client.example/oauth/metadata.json",
		ClientName:   "Coding client",
		RedirectURIs: []string{"https://client.example/callback", "http://127.0.0.1/callback"},
	}
}

func TestValidateClientMetadata(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*ClientMetadata)
		source string
		valid  bool
	}{
		{name: "CIMD defaults", source: metadataFixture().ClientID, valid: true},
		{name: "DCR defaults", valid: true},
		{name: "supported grants", change: func(m *ClientMetadata) {
			m.GrantTypes = []string{"authorization_code", "refresh_token"}
			m.ResponseTypes = []string{"code"}
			m.TokenEndpointAuthMethod = "none"
		}, source: metadataFixture().ClientID, valid: true},
		{name: "DCR basic", change: func(m *ClientMetadata) { m.TokenEndpointAuthMethod = "client_secret_basic" }, valid: true},
		{name: "CIMD basic", change: func(m *ClientMetadata) { m.TokenEndpointAuthMethod = "client_secret_basic" }, source: metadataFixture().ClientID},
		{name: "unsupported authentication", change: func(m *ClientMetadata) { m.TokenEndpointAuthMethod = "private_key_jwt" }},
		{name: "missing name", change: func(m *ClientMetadata) { m.ClientName = "" }},
		{name: "control in name", change: func(m *ClientMetadata) { m.ClientName = "Coding\nclient" }},
		{name: "missing redirects", change: func(m *ClientMetadata) { m.RedirectURIs = nil }},
		{name: "invalid redirect", change: func(m *ClientMetadata) { m.RedirectURIs = []string{"http://client.example/cb"} }},
		{name: "implicit grant", change: func(m *ClientMetadata) { m.GrantTypes = []string{"implicit"} }},
		{name: "token response", change: func(m *ClientMetadata) { m.ResponseTypes = []string{"token"} }},
		{name: "wrong client ID", source: "https://other.example/metadata.json"},
		{name: "case changed client ID", source: "https://CLIENT.example/oauth/metadata.json"},
		{name: "HTTP client ID", source: "http://client.example/metadata.json"},
		{name: "no client ID path", source: "https://client.example"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta := metadataFixture()
			if tc.change != nil {
				tc.change(&meta)
			}
			err := ValidateClientMetadata(meta, tc.source)
			if (err == nil) != tc.valid {
				t.Fatalf("ValidateClientMetadata() = %v, valid = %v", err, tc.valid)
			}
		})
	}
}

func TestOAuthRedirectURI(t *testing.T) {
	t.Parallel()
	tests := []struct {
		registered, requested string
		valid                 bool
	}{
		{"https://client.example/cb?state=fixed", "https://client.example/cb?state=fixed", true},
		{"https://client.example/cb", "https://client.example:443/cb", false},
		{"https://client.example/cb", "https://CLIENT.example/cb", false},
		{"https://client.example/cb", "https://client.example/cb/", false},
		{"https://client.example/a%2Fb", "https://client.example/a/b", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:49152/cb", true},
		{"http://localhost:1234/cb?x=1", "http://localhost:5678/cb?x=1", true},
		{"http://[::1]:1234/cb", "http://[::1]:5678/cb", true},
		{"http://[::1]/cb", "http://[::1]:5678/cb", true},
		{"http://127.0.0.1:1234/cb", "http://localhost:5678/cb", false},
		{"http://127.0.0.1:1234/cb", "http://127.0.0.1:5678/other", false},
		{"http://127.0.0.1:1234/cb?x=1", "http://127.0.0.1:5678/cb?x=2", false},
		{"http://localhost:1234/a%2fb", "http://localhost:5678/a%2Fb", false},
		{"https://127.0.0.1:1234/cb", "https://127.0.0.1:5678/cb", false},
	}
	for _, tc := range tests {
		t.Run(tc.registered+" -> "+tc.requested, func(t *testing.T) {
			t.Parallel()
			if got := OAuthRedirectURI(tc.registered, tc.requested); got != tc.valid {
				t.Fatalf("OAuthRedirectURI() = %v, want %v", got, tc.valid)
			}
		})
	}
	for _, raw := range []string{
		"", "/relative", "//client.example/cb", "myapp:/cb", "http://client.example/cb",
		"http://127.0.0.2/cb", "http://localhost.example/cb", "http://localhost./cb", "http://[0:0:0:0:0:0:0:1]/cb",
		"https://client.example/cb#", "https://client.example/cb#fragment", "https://user@client.example/cb",
		"https://*.example/cb", "https://client.example/*", "https://client.example:/cb",
		"https://client.example:0/cb", "https://client.example:65536/cb", "https://client.example:-1/cb",
		"https://client.example:abc/cb", "https://client.example:443:80/cb", "https://[::ffff:127.0.0.1]/cb",
		"https://[client.example]/cb", "https://[8.8.8.8]/cb", "https://2001:4860:4860::8888:443/cb",
		"https://[fe80::1%25eth0]/cb", "https://bad_host.example/cb", "https://client.example/has space",
		"https://client.example\\@other.example/cb", "http://[::1]:65536/cb",
	} {
		t.Run("invalid "+raw, func(t *testing.T) {
			t.Parallel()
			if OAuthRedirectURI(raw, raw) {
				t.Fatalf("invalid callback matched itself: %q", raw)
			}
			if OAuthRedirectURI("http://localhost/cb", raw) || OAuthRedirectURI(raw, "http://localhost/cb") {
				t.Fatalf("invalid callback matched a valid callback: %q", raw)
			}
		})
	}
}

func TestPublicMetadataIP(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "2606:4700:4700::1111", "2001:4860:4860::8888"} {
		if !publicMetadataIP(netip.MustParseAddr(raw)) {
			t.Errorf("public IP rejected: %s", raw)
		}
	}
	for _, raw := range []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "100.64.0.1", "100.127.255.255", "127.0.0.1", "127.255.255.255",
		"169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.8", "192.0.2.1", "192.88.99.1", "192.168.0.1",
		"198.18.0.1", "198.19.255.255", "198.51.100.1", "203.0.113.1", "224.0.0.1", "239.255.255.255", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "::ffff:8.8.8.8", "fc00::1", "fe80::1", "fe80::1%eth0", "ff02::1",
		"64:ff9b::7f00:1", "64:ff9b:1::1", "100::1", "2001::1", "2001:2::1", "2001:20::1", "2001:db8::1",
		"2002:7f00:1::1", "3fff::1", "4000::1",
	} {
		if publicMetadataIP(netip.MustParseAddr(raw)) {
			t.Errorf("forbidden IP accepted: %s", raw)
		}
	}
	if publicMetadataIP(netip.Addr{}) {
		t.Error("invalid IP accepted")
	}
}

func TestDecodeClientMetadata(t *testing.T) {
	t.Parallel()
	validJSON, err := json.Marshal(metadataFixture())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, body, contentType, encoding string
		status                            int
		valid                             bool
	}{
		{name: "valid", body: string(validJSON), contentType: "application/json", status: 200, valid: true},
		{name: "unknown fields", body: strings.TrimSuffix(string(validJSON), "}") + `,"logo_uri":"http://127.0.0.1/never-fetch"}`, contentType: "application/json", status: 200, valid: true},
		{name: "wrong client", body: strings.ReplaceAll(string(validJSON), "metadata.json", "different.json"), contentType: "application/json", status: 200},
		{name: "invalid JSON", body: "{", contentType: "application/json", status: 200},
		{name: "two documents", body: string(validJSON) + string(validJSON), contentType: "application/json", status: 200},
		{name: "HTML", body: string(validJSON), contentType: "text/html", status: 200},
		{name: "compressed", body: string(validJSON), contentType: "application/json", encoding: "gzip", status: 200},
		{name: "redirect", body: string(validJSON), contentType: "application/json", status: 302},
		{name: "exact size", body: string(validJSON) + strings.Repeat(" ", metadataBodyLimit-len(validJSON)), contentType: "application/json", status: 200, valid: true},
		{name: "over size", body: string(validJSON) + strings.Repeat(" ", metadataBodyLimit+1-len(validJSON)), contentType: "application/json", status: 200},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Content-Type"] = []string{tc.contentType}
				w.Header().Set("Cache-Control", "max-age=120")
				w.Header().Set("Content-Encoding", tc.encoding)
				w.WriteHeader(tc.status)
				// Flush to exercise the streaming bound without Content-Length.
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			resp, err := server.Client().Get(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			meta, ttl, err := decodeClientMetadata(resp, metadataFixture().ClientID)
			if (err == nil) != tc.valid {
				t.Fatalf("decodeClientMetadata() = %v, valid = %v", err, tc.valid)
			}
			if tc.valid && (meta.ClientID != metadataFixture().ClientID || ttl != 2*time.Minute) {
				t.Fatalf("unexpected metadata/TTL: %+v, %s", meta, ttl)
			}
		})
	}
}

func TestMetadataCacheTTL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cache []string
		age   string
		want  time.Duration
	}{
		{want: 0},
		{cache: []string{"public, max-age=60"}, want: time.Minute},
		{cache: []string{"max-age=7200"}, want: time.Hour},
		{cache: []string{"max-age=7200"}, age: "7100", want: 100 * time.Second},
		{cache: []string{"max-age=60, no-store"}},
		{cache: []string{"max-age=60", "No-Cache"}},
		{cache: []string{"max-age=60", "max-age=120"}},
		{cache: []string{"max-age=-1"}},
		{cache: []string{"max-age=9999999999999999999999999"}},
		{cache: []string{"max-age=60"}, age: "60"},
		{cache: []string{"max-age=60"}, age: "-1"},
	} {
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			t.Parallel()
			h := http.Header{"Cache-Control": tc.cache}
			if tc.age != "" {
				h.Set("Age", tc.age)
			}
			if got := metadataCacheTTL(h); got != tc.want {
				t.Fatalf("TTL = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestFetchClientMetadataRejectsNonpublicSources(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	for _, source := range []string{
		server.URL + "/metadata.json", "http://client.example/metadata.json", "https://client.example",
		"https://user@client.example/metadata.json", "https://client.example/metadata.json#fragment",
		"https://127.0.0.1/metadata.json", "https://[::1]/metadata.json", "https://[::ffff:8.8.8.8]/metadata.json",
		"https://169.254.169.254/metadata.json", "https://192.0.2.1/metadata.json", "https://localhost/metadata.json",
	} {
		_, ttl, err := FetchClientMetadata(context.Background(), source)
		if err == nil || ttl != 0 {
			t.Fatalf("unsafe source %q accepted: ttl=%s, err=%v", source, ttl, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("fetch connected to a loopback server")
	}
}

func TestDialMetadataRejectsNonpublicAddresses(t *testing.T) {
	t.Parallel()
	for _, address := range []string{"127.0.0.1:443", "[::1]:443", "[::ffff:8.8.8.8]:443", "169.254.169.254:443", "localhost:443"} {
		conn, err := dialMetadata(context.Background(), "tcp", address)
		if conn != nil {
			conn.Close()
		}
		if err == nil {
			t.Errorf("unsafe dial accepted: %s", address)
		}
	}
}
