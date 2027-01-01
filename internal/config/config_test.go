package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const dir = "/etc/arto"

var path = filepath.Join(dir, "config.toml")

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func deployed(t *testing.T, src string, vars map[string]string) (Config, error) {
	t.Helper()
	return Parse([]byte(src), path, Options{DefaultMode: ModeDeployed, LookupEnv: env(vars)})
}

func mustDeployed(t *testing.T, src string, vars map[string]string) Config {
	t.Helper()
	c, err := deployed(t, src, vars)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantErr(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want %q", parts)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("error %q does not contain %q", err, p)
		}
	}
}

const postgres = `
[storage.data]
backend = "postgres"
url = "${DB}"
`

// offTelemetry is the [telemetry] default: off.
var offTelemetry = Telemetry{ServiceName: DefaultServiceName, SampleRatio: DefaultSampleRatio, MetricsAddr: DefaultMetricsAddr}

// Configurations written while [ui] react chose the interface still start.
func TestRetiredReactSetting(t *testing.T) {
	t.Parallel()
	for _, mode := range []Mode{ModeLocal, ModeDeployed} {
		for src, notes := range map[string]int{"": 0, "[ui]\nreact = true\n": 1, "[ui]\nreact = false\n": 1} {
			cfg, err := Parse([]byte(src), path, Options{DefaultMode: mode})
			if err != nil || len(cfg.Notes) != notes || strings.Contains(cfg.Redacted(), "react") {
				t.Errorf("%s %q: notes %q, %v", mode, src, cfg.Notes, err)
			}
		}
	}
}

func TestDeployedDefaults(t *testing.T) {
	c := mustDeployed(t, "", nil)
	want := Config{
		Path: path, Mode: ModeDeployed, BaseURL: DefaultBaseURL, LogLevel: DefaultLogLevel,
		Server: Server{Addr: DefaultAddr}, Site: Site{Name: DefaultSiteName, Icon: SiteIconStable},
		Storage: Storage{
			Data:  Data{Backend: DataSQLite, Path: filepath.Join(dir, "arto.db")},
			Files: Files{Backend: FilesFilesystem, Path: filepath.Join(dir, "files")},
		},
		Telemetry: offTelemetry,
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %#v\nwant %#v", c, want)
	}
	if c.SlogLevel() != slog.LevelInfo || c.GoogleConfigured() {
		t.Errorf("level %v, google %v", c.SlogLevel(), c.GoogleConfigured())
	}

	c = mustDeployed(t, postgres, map[string]string{"DB": "postgres://db/arto"})
	if d := c.Storage.Data; d.Backend != DataPostgres || d.URL.Reveal() != "postgres://db/arto" || d.MaxConns != DefaultMaxConns || d.Path != "" {
		t.Errorf("postgres data = %+v", d)
	}
}

func TestLocalDefaults(t *testing.T) {
	c, err := Parse(nil, path, Options{DefaultMode: ModeLocal})
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Path: path, Mode: ModeLocal,
		Storage: Storage{
			Data:  Data{Backend: DataSQLite, Path: filepath.Join(dir, "arto.db")},
			Files: Files{Backend: FilesFilesystem, Path: filepath.Join(dir, "files")},
		},
		Telemetry: offTelemetry,
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %#v\nwant %#v", c, want)
	}
	written, err := Parse([]byte(DefaultLocal), path, Options{DefaultMode: ModeDeployed})
	if err != nil || !reflect.DeepEqual(written, want) {
		t.Errorf("DefaultLocal = %#v, %v; want %#v", written, err, want)
	}
}

func TestFullDeployed(t *testing.T) {
	src := `
mode = "deployed"
base_url = "https://arto.example.com/"
log_level = "WARN"

[server]
addr = "127.0.0.1:9000"
shutdown_drain = "5s"
cookie_namespace = "dev_tree-8090"

[site]
name = " Arto "
description = "Notes"
icon = "dev"

[storage.data]
backend = "postgres"
url = "${DB}"
max_conns = 20

[storage.files]
backend = "s3"
bucket = "arto"
endpoint = "https://s3.example.com/"
region = "auto"
prefix = "media/"
access_key_id = "${KEY}"
secret_access_key = "${SECRET}"

[auth.google]
client_id = "id"
client_secret = "${GOOGLE}"

[openai]
apps_challenge = "token"
`
	c := mustDeployed(t, src, map[string]string{"DB": "postgres://u:pw@db/arto", "KEY": "AKID", "SECRET": "s3secret", "GOOGLE": "gsecret"})
	if c.BaseURL != "https://arto.example.com" || c.LogLevel != "warn" || c.SlogLevel() != slog.LevelWarn {
		t.Errorf("top level = %q %q", c.BaseURL, c.LogLevel)
	}
	if c.Server != (Server{Addr: "127.0.0.1:9000", ShutdownDrain: 5 * time.Second, CookieNamespace: "dev_tree-8090"}) {
		t.Errorf("server = %+v", c.Server)
	}
	if c.Site != (Site{Name: "Arto", Description: "Notes", Icon: SiteIconDev}) || c.OpenAI.AppsChallenge != "token" {
		t.Errorf("site = %+v, openai = %+v", c.Site, c.OpenAI)
	}
	if c.Storage.Data.MaxConns != 20 || c.Storage.Data.URL.Reveal() != "postgres://u:pw@db/arto" {
		t.Errorf("data = %+v", c.Storage.Data)
	}
	f := c.Storage.Files
	if f.Backend != FilesS3 || f.Bucket != "arto" || f.Endpoint != "https://s3.example.com" || f.Region != "auto" ||
		f.Prefix != "media/" || f.AccessKeyID.Reveal() != "AKID" || f.SecretAccessKey.Reveal() != "s3secret" || f.Path != "" {
		t.Errorf("files = %+v", f)
	}
	if !c.GoogleConfigured() || c.Auth.Google.ClientSecret.Reveal() != "gsecret" {
		t.Errorf("google = %+v", c.Auth.Google)
	}
}

func TestStrictKeys(t *testing.T) {
	for _, src := range []string{
		`unknown = 1`,
		"[server]\nadr = \":8080\"",
		"[storage.data]\nur = \"x\"",
		"[storage.blob]\npath = \"x\"",
		"[auth.github]\nclient_id = \"x\"",
		"[telemetry]\notlp_endpont = \"x\"",
	} {
		_, err := deployed(t, src, nil)
		wantErr(t, err, path, "unknown key")
	}
	_, err := deployed(t, "[server]\nadr = \":8080\"\nsite_name = \"x\"", nil)
	wantErr(t, err, "server.adr", "server.site_name")
	_, err = deployed(t, "[storage.data]\nmax_conns = \"ten\"", nil)
	wantErr(t, err, "max_conns")
	_, err = deployed(t, "mode = ", nil)
	wantErr(t, err, path)
}

func TestExpansion(t *testing.T) {
	vars := map[string]string{"HOST": "db.example.com", "EMPTY": "", "PW": "p$w{d}"}
	for _, tc := range []struct{ value, want string }{
		{"plain", "plain"},
		{"${HOST}", "db.example.com"},
		{"postgres://u:${PW}@${HOST}/arto", "postgres://u:p$w{d}@db.example.com/arto"},
		{"a${EMPTY}b", "ab"},
		{"$${HOST}", "${HOST}"},
		{"$$${HOST}", "$${HOST}"}, // left to right: "$", then "$${"
		{"cost $5 and $HOST", "cost $5 and $HOST"},
		{"trailing $", "trailing $"},
	} {
		c, err := deployed(t, "[site]\ndescription = '"+tc.value+"'", vars)
		if err != nil || c.Site.Description != tc.want {
			t.Errorf("%q expands to %q, %v; want %q", tc.value, c.Site.Description, err, tc.want)
		}
	}
	// Expansion runs after parsing: a value cannot inject TOML.
	c, err := deployed(t, "[site]\nname = \"${NAME}\"", map[string]string{"NAME": "x\"\nunknown = \"y"})
	if err != nil || c.Site.Name != "x\"\nunknown = \"y" {
		t.Errorf("injected name = %q, %v", c.Site.Name, err)
	}
	// Expanded values are validated like literal ones.
	_, err = deployed(t, `base_url = "${URL}"`, map[string]string{"URL": "ftp://x"})
	wantErr(t, err, "base_url", "ftp://x")
}

func TestExpansionErrors(t *testing.T) {
	_, err := deployed(t, postgres, nil)
	wantErr(t, err, path, "storage.data.url", "DB", "not set")
	_, err = deployed(t, "[auth.google]\nclient_id = \"id\"\nclient_secret = \"${GOOGLE_SECRET}\"", nil)
	wantErr(t, err, "auth.google.client_secret", "GOOGLE_SECRET", "not set")
	for _, v := range []string{"${UNCLOSED", "${}", "${1X}", "${A-B}"} {
		_, err := deployed(t, "[site]\nname = '"+v+"'", nil)
		wantErr(t, err, "site.name", "$${")
	}
}

func TestPathResolution(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"data/arto.db", filepath.Join(dir, "data", "arto.db")},
		{"../var/arto.db", "/etc/var/arto.db"},
		{"/var/lib/arto/arto.db", "/var/lib/arto/arto.db"},
		{"${STATE}/arto.db", "/srv/state/arto.db"},
	} {
		c := mustDeployed(t, "[storage.data]\npath = '"+tc.value+"'\n[storage.files]\npath = '"+tc.value+"'",
			map[string]string{"STATE": "/srv/state"})
		if c.Storage.Data.Path != tc.want || c.Storage.Files.Path != tc.want {
			t.Errorf("%q resolves to %q / %q, want %q", tc.value, c.Storage.Data.Path, c.Storage.Files.Path, tc.want)
		}
	}
	_, err := deployed(t, "[storage.data]\npath = ''", nil)
	wantErr(t, err, "storage.data.path must not be empty")
	if _, err := Parse(nil, "config.toml", Options{DefaultMode: ModeDeployed}); err == nil {
		t.Error("relative config path accepted")
	}

	// Load resolves against the file's absolute directory.
	root := t.TempDir()
	file := filepath.Join(root, "arto.toml")
	if err := os.WriteFile(file, []byte("[storage.data]\npath = 'db/arto.db'"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	c, err := Load("arto.toml", Options{DefaultMode: ModeDeployed})
	if err != nil || c.Path != file || c.Storage.Data.Path != filepath.Join(root, "db", "arto.db") {
		t.Fatalf("Load = %q %q, %v", c.Path, c.Storage.Data.Path, err)
	}
	_, err = Load(filepath.Join(root, "missing.toml"), Options{DefaultMode: ModeDeployed})
	wantErr(t, err, "missing.toml")
}

func TestValidation(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"mode", `mode = "hosted"`, []string{`mode "hosted" must be local or deployed`}},
		{"base url", `base_url = "localhost:8080"`, []string{"base_url", "absolute http(s) URL"}},
		{"base url query", `base_url = "https://x.example?a=1"`, []string{"base_url"}},
		{"log level", `log_level = "loud"`, []string{"log_level", "debug, info, warn or error"}},
		{"drain", "[server]\nshutdown_drain = '-1s'", []string{"server.shutdown_drain", "non-negative duration"}},
		{"drain unit", "[server]\nshutdown_drain = '5'", []string{"server.shutdown_drain"}},
		{"namespace", "[server]\ncookie_namespace = 'semi;colon'", []string{"server.cookie_namespace", "at most 64"}},
		{"namespace length", "[server]\ncookie_namespace = '" + strings.Repeat("a", 65) + "'", []string{"server.cookie_namespace"}},
		{"privacy url", "[site]\nprivacy_url = 'javascript:alert(1)'", []string{"site.privacy_url"}},
		{"site icon", "[site]\nicon = 'yellow'", []string{"site.icon", "stable or dev"}},
		{"terms url", "[site]\nterms_url = 'example.com/terms'", []string{"site.terms_url"}},
		{"proxy", "[rate_limit]\ntrusted_proxies = ['proxy.internal']", []string{"rate_limit.trusted_proxies", "must be an IP address or a range"}},
		{"google half", "[auth.google]\nclient_id = 'id'", []string{"client_id and auth.google.client_secret must be set together"}},
		{"data backend", "[storage.data]\nbackend = 'mysql'", []string{`storage.data.backend "mysql" must be sqlite or postgres`}},
		{"postgres url", "[storage.data]\nbackend = 'postgres'", []string{"storage.data.url is required", "${ARTO_DATABASE_URL}"}},
		{"postgres empty url", "[storage.data]\nbackend = 'postgres'\nurl = '${DB}'", []string{"storage.data.url is required"}},
		{"max conns", "[storage.data]\nbackend = 'postgres'\nurl = 'postgres://x'\nmax_conns = 1", []string{"storage.data.max_conns 1 must be at least 2"}},
		{"sqlite url", "[storage.data]\nurl = 'postgres://x'", []string{`storage.data.url does not apply to backend = "sqlite"`}},
		{"sqlite max conns", "[storage.data]\nmax_conns = 5", []string{`storage.data.max_conns does not apply to backend = "sqlite"`}},
		{"postgres path", postgres + "path = 'arto.db'", []string{`storage.data.path does not apply to backend = "postgres"`}},
		{"files backend", "[storage.files]\nbackend = 'gcs'", []string{`storage.files.backend "gcs" must be filesystem, s3 or memory`}},
		{"memory path", "[storage.files]\nbackend = 'memory'\npath = 'files'", []string{`storage.files.path does not apply to backend = "memory"`}},
		{"memory bucket", "[storage.files]\nbackend = 'memory'\nbucket = 'b'", []string{`storage.files.bucket does not apply to backend = "memory"`}},
		{"filesystem bucket", "[storage.files]\nbucket = 'x'", []string{`storage.files.bucket does not apply to backend = "filesystem"`}},
		{"filesystem keys", "[storage.files]\nsecret_access_key = 'x'", []string{`storage.files.secret_access_key does not apply`}},
		{"s3 path", "[storage.files]\nbackend = 's3'\nbucket = 'b'\nendpoint = 'https://s3'\npath = 'x'", []string{`storage.files.path does not apply to backend = "s3"`}},
		{"s3 bucket", "[storage.files]\nbackend = 's3'\nendpoint = 'https://s3'", []string{"storage.files.bucket is required"}},
		{"s3 endpoint", "[storage.files]\nbackend = 's3'\nbucket = 'b'", []string{"storage.files.endpoint is required"}},
		{"s3 bare host", "[storage.files]\nbackend = 's3'\nbucket = 'b'\nendpoint = 's3.example.com'", []string{"storage.files.endpoint", "http(s) URL without path"}},
		{"s3 endpoint path", "[storage.files]\nbackend = 's3'\nbucket = 'b'\nendpoint = 'https://s3.example.com/arto'", []string{"storage.files.endpoint"}},
		{"s3 prefix", "[storage.files]\nbackend = 's3'\nbucket = 'b'\nendpoint = 'http://minio:9000'\nprefix = '/media'", []string{"storage.files.prefix", "must not start with /"}},
		{"s3 half keys", "[storage.files]\nbackend = 's3'\nbucket = 'b'\nendpoint = 'http://minio:9000'\naccess_key_id = 'k'", []string{"access_key_id and storage.files.secret_access_key must be set together"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := deployed(t, tc.src, map[string]string{"DB": ""})
			wantErr(t, err, append([]string{path}, tc.want...)...)
		})
	}
	// Plain-http S3 endpoints (local MinIO, Garage) and keyless S3 are valid.
	c := mustDeployed(t, "[storage.files]\nbackend = 's3'\nbucket = 'b'\nendpoint = 'http://minio:9000'", nil)
	if c.Storage.Files.Endpoint != "http://minio:9000" || c.Storage.Files.AccessKeyID.IsSet() {
		t.Errorf("files = %+v", c.Storage.Files)
	}
	// The memory backend takes no other keys.
	c = mustDeployed(t, "[storage.files]\nbackend = 'memory'", nil)
	if c.Storage.Files != (Files{Backend: FilesMemory}) {
		t.Errorf("memory files = %+v", c.Storage.Files)
	}
}

func TestTelemetry(t *testing.T) {
	// Both modes accept [telemetry]; values expand like every string.
	src := `
[telemetry]
enabled = true
service_name = "arto-eu"
sample_ratio = 0.25
otlp_endpoint = "https://otel.example.com:4318/otlp/"
otlp_headers = { "x-api-key" = "${OTEL_KEY}", Authorization = "Bearer ${OTEL_TOKEN}" }
prometheus = true
metrics_addr = "0.0.0.0:9464"
`
	vars := map[string]string{"OTEL_KEY": "key-value", "OTEL_TOKEN": "token-value"}
	for _, mode := range []Mode{ModeDeployed, ModeLocal} {
		c, err := Parse([]byte(src), path, Options{DefaultMode: mode, LookupEnv: env(vars)})
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		tel := c.Telemetry
		if !tel.Enabled || tel.ServiceName != "arto-eu" || tel.SampleRatio != 0.25 || !tel.Prometheus ||
			tel.OTLPEndpoint != "https://otel.example.com:4318/otlp" || tel.MetricsAddr != "0.0.0.0:9464" ||
			len(tel.OTLPHeaders) != 2 || tel.OTLPHeaders["x-api-key"].Reveal() != "key-value" ||
			tel.OTLPHeaders["Authorization"].Reveal() != "Bearer token-value" {
			t.Errorf("%s: telemetry = %+v", mode, tel)
		}
	}
	// One exporter is enough; sample_ratio 0 samples no new traces.
	c := mustDeployed(t, "[telemetry]\nenabled = true\nprometheus = true\nsample_ratio = 0", nil)
	if c.Telemetry.SampleRatio != 0 || c.Telemetry.MetricsAddr != DefaultMetricsAddr || c.Telemetry.OTLPEndpoint != "" {
		t.Errorf("prometheus only = %+v", c.Telemetry)
	}
	// Settings are checked while telemetry is off too.
	c = mustDeployed(t, "[telemetry]\notlp_endpoint = 'http://collector:4318'", nil)
	if c.Telemetry.Enabled || c.Telemetry.OTLPEndpoint != "http://collector:4318" {
		t.Errorf("off with endpoint = %+v", c.Telemetry)
	}

	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"no exporter", "enabled = true", []string{"telemetry.enabled needs an exporter"}},
		{"no exporter prometheus off", "enabled = true\nprometheus = false\notlp_endpoint = ''", []string{"telemetry.enabled needs an exporter"}},
		{"ratio high", "sample_ratio = 1.5", []string{"telemetry.sample_ratio 1.5 must be between 0 and 1"}},
		{"ratio negative", "sample_ratio = -0.1", []string{"telemetry.sample_ratio"}},
		{"ratio nan", "sample_ratio = nan", []string{"telemetry.sample_ratio"}},
		{"endpoint", "otlp_endpoint = 'otel:4318'", []string{"telemetry.otlp_endpoint", "absolute http(s) URL"}},
		{"endpoint query", "otlp_endpoint = 'https://otel?x=1'", []string{"telemetry.otlp_endpoint"}},
		{"header name", "otlp_endpoint = 'https://otel'\notlp_headers = { 'bad name' = 'x' }", []string{`"bad name" is not a valid HTTP header name`}},
		{"header value", "otlp_endpoint = 'https://otel'\notlp_headers = { k = \"a\\nb\" }", []string{"telemetry.otlp_headers.k must not contain line breaks"}},
		{"header unset var", "otlp_endpoint = 'https://otel'\notlp_headers = { k = '${NOPE}' }", []string{"telemetry.otlp_headers.k references environment variable NOPE"}},
		{"headers without endpoint", "otlp_headers = { k = 'v' }", []string{"telemetry.otlp_headers needs telemetry.otlp_endpoint"}},
		{"metrics addr", "prometheus = true\nmetrics_addr = '9464'", []string{"telemetry.metrics_addr \"9464\" must be host:port"}},
		{"metrics addr empty", "prometheus = true\nmetrics_addr = ''", []string{"telemetry.metrics_addr must not be empty"}},
		{"header type", "otlp_headers = { k = 1 }", []string{"otlp_headers"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := deployed(t, "[telemetry]\n"+tc.src, nil)
			wantErr(t, err, append([]string{path}, tc.want...)...)
		})
	}
}

func TestTeams(t *testing.T) {
	local := func(src string) (Config, error) {
		return Parse([]byte(src), path, Options{DefaultMode: ModeLocal})
	}
	for _, tc := range []struct {
		src  string
		want bool
	}{{"", false}, {"[teams]", false}, {"[teams]\nenabled = false", false}, {"[teams]\nenabled = true", true}} {
		if c := mustDeployed(t, tc.src, nil); c.Teams.Enabled != tc.want {
			t.Errorf("deployed %q: teams = %+v, want enabled %v", tc.src, c.Teams, tc.want)
		}
		if tc.want {
			continue
		}
		if c, err := local(tc.src); err != nil || c.Teams.Enabled {
			t.Errorf("local %q: teams = %+v, %v", tc.src, c.Teams, err)
		}
	}
	// Local Arto is single-owner: an explicit true is an actionable error.
	_, err := local("[teams]\nenabled = true")
	wantErr(t, err, path, "teams.enabled = true applies only to deployed mode", "set enabled = false or remove [teams]")
	if !errors.Is(err, ErrLocalTeams) {
		t.Errorf("local teams error %v is not ErrLocalTeams", err)
	}
	// The redacted view shows the default and parses back in local mode.
	c, err := local("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.Redacted(), "[teams]\nenabled = false") {
		t.Errorf("local Redacted() lacks [teams]:\n%s", c.Redacted())
	}
	if back, err := local(c.Redacted()); err != nil || !reflect.DeepEqual(back, c) {
		t.Errorf("local Redacted() round trip = %+v, %v", back, err)
	}
	// Strict keys and TOML booleans: no strings, numbers or expansion.
	for _, src := range []string{
		"[teams]\nname = 'x'", "[teams]\nenabled = 'true'", "[teams]\nenabled = 1",
		"[teams]\nenabled = '${ON}'", "teams = true", "[teams.enabled]",
	} {
		for mode, parse := range map[Mode]func(string) (Config, error){
			ModeDeployed: func(s string) (Config, error) { return deployed(t, s, map[string]string{"ON": "true"}) },
			ModeLocal:    local,
		} {
			if _, err := parse(src); err == nil {
				t.Errorf("%s accepted %q", mode, src)
			}
		}
	}
}

func TestRateLimit(t *testing.T) {
	if c := mustDeployed(t, "", nil); c.RateLimit.Enabled {
		t.Error("rate limits are on by default")
	}
	c := mustDeployed(t, "[rate_limit]\nenabled = true\ntrusted_proxies = ['10.1.2.3/8', '::1', '${PROXY}']", map[string]string{"PROXY": "192.0.2.7"})
	want := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128"), netip.MustParsePrefix("192.0.2.7/32")}
	if !c.RateLimit.Enabled || !slices.Equal(c.RateLimit.TrustedProxies, want) {
		t.Errorf("rate limit = %+v, want %v", c.RateLimit, want)
	}
	if back := mustDeployed(t, c.Redacted(), nil); !reflect.DeepEqual(back.RateLimit, c.RateLimit) {
		t.Errorf("Redacted() round trip = %+v", back.RateLimit)
	}
}

func TestLocalRejectsDeployedKeys(t *testing.T) {
	for _, src := range []string{
		`base_url = "http://localhost"`, `log_level = "debug"`, "[server]\naddr = ':1'", "[site]\nname = 'x'",
		"[auth.google]\nclient_id = 'x'", "[openai]\napps_challenge = 'x'",
		"[rate_limit]\nenabled = true",
	} {
		_, err := Parse([]byte(src), path, Options{DefaultMode: ModeLocal})
		wantErr(t, err, path, "applies only to deployed mode")
	}
	// Mode is independent of the backends: local on Postgres parses; app
	// composition decides what it supports.
	c, err := Parse([]byte(postgres), path, Options{DefaultMode: ModeLocal, LookupEnv: env(map[string]string{"DB": "postgres://x"})})
	if err != nil || c.Mode != ModeLocal || c.Storage.Data.Backend != DataPostgres {
		t.Errorf("local postgres = %+v, %v", c, err)
	}
	// An explicit mode overrides the entry point's default.
	c, err = Parse([]byte(`mode = "deployed"`), path, Options{DefaultMode: ModeLocal})
	if err != nil || c.Mode != ModeDeployed || c.Site.Name != DefaultSiteName {
		t.Errorf("explicit deployed = %+v, %v", c, err)
	}
}

func TestRedaction(t *testing.T) {
	secrets := map[string]string{"DB": "postgres://u:hunter2@db/arto?password=hunter3", "GOOGLE": "gsecret-value",
		"KEY": "AKIDVALUE", "SECRET": "s3secret-value", "OTEL": "otelsecret-value"}
	src := postgres + `
[storage.files]
backend = "s3"
bucket = "arto"
endpoint = "https://s3.example.com"
access_key_id = "${KEY}"
secret_access_key = "${SECRET}"
[auth.google]
client_id = "client-id"
client_secret = "${GOOGLE}"
[telemetry]
enabled = true
otlp_endpoint = "https://otel.example.com"
otlp_headers = { "x-api-key" = "${OTEL}" }
[teams]
enabled = true
`
	c := mustDeployed(t, src, secrets)
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	logger.Info("cfg", "config", c, "data", c.Storage.Data, "url", c.Storage.Data.URL)
	slog.New(slog.NewTextHandler(&logs, nil)).Info("cfg", "config", c, "files", c.Storage.Files)
	jsonOut, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{
		"%v": fmt.Sprintf("%v", c), "%+v": fmt.Sprintf("%+v", c), "%#v": fmt.Sprintf("%#v", c),
		"%s": fmt.Sprintf("%s|", c), "%q url": fmt.Sprintf("%q %x", c.Storage.Data.URL, c.Storage.Data.URL),
		"%#v data": fmt.Sprintf("%#v %+v", c.Storage.Data, c.Auth), "redacted": c.Redacted(),
		"%#v telemetry": fmt.Sprintf("%#v %+v %v", c.Telemetry, c.Telemetry, c.Telemetry.OTLPHeaders),
		"json":          string(jsonOut), "logs": logs.String(),
	}
	for name, out := range outputs {
		for _, s := range []string{"hunter2", "hunter3", "gsecret-value", "AKIDVALUE", "s3secret-value", "otelsecret-value"} {
			if strings.Contains(out, s) {
				t.Errorf("%s output leaks %q:\n%s", name, s, out)
			}
		}
	}
	if !strings.Contains(outputs["%#v data"], redacted) {
		t.Errorf("%%#v of data = %s", outputs["%#v data"])
	}
	for _, want := range []string{`mode = "deployed"`, `url = "[redacted]"`, `client_secret = "[redacted]"`,
		`secret_access_key = "[redacted]"`, `client_id = "client-id"`, `max_conns = 10`, `endpoint = "https://s3.example.com"`,
		`otlp_endpoint = "https://otel.example.com"`, `x-api-key = "[redacted]"`, `sample_ratio = 1.0`, "[teams]\nenabled = true"} {
		if !strings.Contains(c.Redacted(), want) {
			t.Errorf("Redacted() lacks %q:\n%s", want, c.Redacted())
		}
	}
	// The redacted view parses back to the same non-secret configuration.
	back, err := Parse([]byte(c.Redacted()), path, Options{})
	if err != nil || back.Storage.Files.Endpoint != c.Storage.Files.Endpoint || back.Site != c.Site ||
		back.Telemetry.OTLPEndpoint != c.Telemetry.OTLPEndpoint || !back.Telemetry.Enabled || !back.Teams.Enabled {
		t.Errorf("Redacted() round trip = %+v, %v", back, err)
	}
	if NewSecret("").String() != "" || !NewSecret("x").IsSet() {
		t.Error("empty secret printed or set secret unset")
	}
}

func TestLoadLocal(t *testing.T) {
	data := t.TempDir()
	if err := os.Chmod(data, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(data, LocalFile)

	c, exists, err := ReadLocal(data, nil)
	if err != nil || exists || len(c.Notes) != 0 || c.Mode != ModeLocal || c.Storage.Data.Path != filepath.Join(data, "arto.db") {
		t.Fatalf("ReadLocal before first boot = %+v, %v, %v", c, exists, err)
	}
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		t.Fatalf("ReadLocal wrote %s: %v", file, err)
	}

	c, created, err := LoadLocal(data, nil)
	if err != nil || !created || len(c.Notes) != 0 || c.Storage.Data.Path != filepath.Join(data, "arto.db") || c.Path != file {
		t.Fatalf("first LoadLocal = %+v, %v, %v", c, created, err)
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("written config: %v, %v", info, err)
	}
	if got, _ := os.ReadFile(file); string(got) != DefaultLocal {
		t.Errorf("written config = %q", got)
	}
	entries, err := os.ReadDir(data)
	if err != nil || len(entries) != 1 {
		t.Errorf("data dir after write = %v, %v (temporary file left behind?)", entries, err)
	}

	// Later boots reuse the file, including the owner's edits.
	edited := "mode = \"local\"\n[ui]\nreact = false\n[storage.data]\npath = \"${ARTO_TEST_DIR}/other.db\"\n"
	if err := os.WriteFile(file, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	lookup := env(map[string]string{"ARTO_TEST_DIR": "/srv"})
	c, created, err = LoadLocal(data, lookup)
	if err != nil || created || len(c.Notes) != 1 || c.Storage.Data.Path != "/srv/other.db" {
		t.Fatalf("second LoadLocal = %+v, %v, %v", c, created, err)
	}
	if got, _ := os.ReadFile(file); string(got) != edited {
		t.Errorf("LoadLocal rewrote an existing config: %q", got)
	}
	c, exists, err = ReadLocal(data, lookup)
	if err != nil || !exists || len(c.Notes) != 1 || c.Storage.Data.Path != "/srv/other.db" {
		t.Errorf("ReadLocal = %+v, %v, %v", c, exists, err)
	}

	// Invalid local files fail without being replaced.
	if err := os.WriteFile(file, []byte("[server]\naddr = ':1'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = LoadLocal(data, nil)
	wantErr(t, err, file, "applies only to deployed mode")
}

func TestLoadLocalRefusesUnsafeFile(t *testing.T) {
	data := t.TempDir()
	file := filepath.Join(data, LocalFile)
	if err := os.WriteFile(file, []byte(DefaultLocal), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o666); err != nil {
		t.Fatal(err)
	}
	_, _, err := LoadLocal(data, nil)
	wantErr(t, err, file, "writable only by its owner")

	target := filepath.Join(t.TempDir(), "elsewhere.toml")
	if err := os.WriteFile(target, []byte(DefaultLocal), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
	_, _, err = ReadLocal(data, nil)
	wantErr(t, err, file, "regular file")
	if _, _, err := LoadLocal(data, nil); err == nil {
		t.Error("LoadLocal followed a symlink")
	}
	if info, err := os.Lstat(file); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("LoadLocal replaced the symlink: %v, %v", info, err)
	}
}
