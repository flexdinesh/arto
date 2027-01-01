// Package config loads the runtime configuration from one TOML file
// (ADR 0025). Deployed mode reads the file given by `arto -config <path>`;
// local mode reads <data dir>/config.toml and writes a default one on first
// boot (LoadLocal).
//
// Keys are strict: an unknown key is an error. After parsing, ${VAR} in a
// string value expands to the environment variable VAR ("$${" is a literal
// "${"); an unset variable is an error. Secrets arrive only through
// expansion and are held as Secret, which never prints its value.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the validated runtime configuration. Fields that apply only to
// deployed mode stay zero in local mode.
type Config struct {
	// Path is the absolute path of the file the configuration came from;
	// relative paths in it resolve against its directory.
	Path      string
	Mode      Mode
	BaseURL   string // absolute http(s), no trailing slash
	LogLevel  string // debug, info, warn or error
	Server    Server
	Site      Site
	Storage   Storage
	Auth      Auth
	OpenAI    OpenAI
	Telemetry Telemetry
	Teams     Teams
	RateLimit RateLimit
	// Notes name accepted settings that no longer do anything, for startup
	// logs and arto config check.
	Notes []string
}

// Server is the [server] table.
type Server struct {
	Addr string
	// ShutdownDrain is how long the server keeps serving after reporting
	// not-ready, so load balancers stop routing before the listener closes.
	ShutdownDrain   time.Duration
	CookieNamespace string // optional browser cookie namespace
}

// Site is the [site] table.
type Site struct {
	Name        string
	Description string
	// PrivacyURL and TermsURL are the operator's own pages, linked in
	// settings; empty shows no link.
	PrivacyURL string
	TermsURL   string
	Icon       SiteIcon
}

// SiteIcon is the icon set browsers, installed web apps and the app show.
type SiteIcon string

const (
	SiteIconStable SiteIcon = "stable"
	SiteIconDev    SiteIcon = "dev" // yellow, so a test or staging copy stands out
)

// Storage is the [storage] table.
type Storage struct {
	Data  Data
	Files Files
}

// DataBackend is the database engine.
type DataBackend string

const (
	DataSQLite   DataBackend = "sqlite"
	DataPostgres DataBackend = "postgres"
)

// Data is the [storage.data] table.
type Data struct {
	Backend DataBackend
	Path    string // sqlite: absolute database file path
	// URL is the Postgres connection string (postgres:// URL or key=value
	// DSN). It may hold a password.
	URL      Secret
	MaxConns int // postgres: connection budget shared by the store's pools
}

// FilesBackend is the blob store for uploaded files.
type FilesBackend string

const (
	FilesFilesystem FilesBackend = "filesystem"
	FilesS3         FilesBackend = "s3"
	// FilesMemory keeps files in the process: they are lost when it exits.
	// For tests and throwaway runs.
	FilesMemory FilesBackend = "memory"
)

// Files is the [storage.files] table: where uploaded image bytes live
// (an internal/blob driver, chosen in internal/backends).
type Files struct {
	Backend         FilesBackend
	Path            string // filesystem: absolute directory
	Bucket          string // s3
	Endpoint        string // s3: absolute http(s) URL without path
	Region          string // s3, optional
	Prefix          string // s3, optional key prefix
	AccessKeyID     Secret // s3, optional (both keys or neither)
	SecretAccessKey Secret
}

// Auth is the [auth] table.
type Auth struct{ Google Google }

// Google is the [auth.google] table: the OAuth client people sign up and
// sign in with. Both or neither; without them only password accounts can
// sign in.
type Google struct {
	ClientID     string
	ClientSecret Secret
}

// OpenAI is the [openai] table.
type OpenAI struct {
	// AppsChallenge is the domain verification token OpenAI's plugin portal
	// issues, served at /.well-known/openai-apps-challenge. Optional.
	AppsChallenge string
}

// Telemetry is the [telemetry] table (ADR 0031): OpenTelemetry traces and
// metrics, off by default. It applies to both modes.
type Telemetry struct {
	// Enabled is the master switch: false sets up no provider, exporter or
	// listener.
	Enabled     bool
	ServiceName string
	// SampleRatio is the share of new traces sampled, in [0, 1]; a request
	// with a sampled parent follows the parent.
	SampleRatio float64
	// OTLPEndpoint is the OTLP/HTTP base URL (traces go to /v1/traces,
	// metrics to /v1/metrics under it); empty exports nothing over OTLP.
	OTLPEndpoint string
	// OTLPHeaders are sent with every OTLP export, typically an API key.
	OTLPHeaders map[string]Secret
	// Prometheus serves metrics at /metrics on MetricsAddr, a listener
	// separate from the app's.
	Prometheus  bool
	MetricsAddr string
}

// Teams is the [teams] table: the deployed collaboration capability, off
// by default. It is read at start, so every deployed replica must use the
// same value; it is independent of the mode persisted in the database,
// the storage backends and the signup settings admins keep in the
// database. Local mode accepts it only off: the local product stays
// single-owner.
type Teams struct {
	Enabled bool
}

// RateLimit is the [rate_limit] table, off by default: limits on password
// attempts per account and on sign-in and app registration per client
// address (ADR 0064).
type RateLimit struct {
	Enabled bool
	// TrustedProxies are the reverse proxies whose X-Forwarded-For names
	// the client. Empty, the client is the connection's peer.
	TrustedProxies []netip.Prefix
}

// GoogleConfigured reports whether Google sign-in is configured.
func (c Config) GoogleConfigured() bool { return c.Auth.Google.ClientID != "" }

const (
	DefaultAddr       = ":8080"
	DefaultBaseURL    = "http://localhost:8080"
	DefaultSiteName   = "arto"
	DefaultLogLevel   = "info"
	DefaultMaxConns   = 10
	DefaultSQLitePath = "arto.db"
	DefaultFilesPath  = "files"

	DefaultServiceName = "arto"
	DefaultSampleRatio = 1.0
	DefaultMetricsAddr = "127.0.0.1:9464"
)

// Options tunes Load and Parse.
type Options struct {
	// DefaultMode applies when the file omits mode: deployed for
	// `arto -config`, local for the data directory's config.toml.
	DefaultMode Mode
	// LookupEnv resolves ${VAR} references, typically os.LookupEnv.
	LookupEnv func(string) (string, bool)
}

// Load reads and validates the configuration file at path.
func Load(path string, opts Options) (Config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return Config{}, fmt.Errorf("config: read %w", err)
	}
	return Parse(data, abs, opts)
}

// raw mirrors the file. Every string may hold ${VAR} references.
type raw struct {
	Mode     string `toml:"mode"`
	BaseURL  string `toml:"base_url"`
	LogLevel string `toml:"log_level"`
	Server   struct {
		Addr            string `toml:"addr"`
		ShutdownDrain   string `toml:"shutdown_drain"`
		CookieNamespace string `toml:"cookie_namespace"`
	} `toml:"server"`
	Site struct {
		Name        string `toml:"name"`
		Description string `toml:"description"`
		PrivacyURL  string `toml:"privacy_url"`
		TermsURL    string `toml:"terms_url"`
		Icon        string `toml:"icon"`
	} `toml:"site"`
	Storage struct {
		Data struct {
			Backend  string `toml:"backend"`
			Path     string `toml:"path"`
			URL      string `toml:"url"`
			MaxConns int    `toml:"max_conns"`
		} `toml:"data"`
		Files struct {
			Backend         string `toml:"backend"`
			Path            string `toml:"path"`
			Bucket          string `toml:"bucket"`
			Endpoint        string `toml:"endpoint"`
			Region          string `toml:"region"`
			Prefix          string `toml:"prefix"`
			AccessKeyID     string `toml:"access_key_id"`
			SecretAccessKey string `toml:"secret_access_key"`
		} `toml:"files"`
	} `toml:"storage"`
	Auth struct {
		Google struct {
			ClientID     string `toml:"client_id"`
			ClientSecret string `toml:"client_secret"`
		} `toml:"google"`
	} `toml:"auth"`
	OpenAI struct {
		AppsChallenge string `toml:"apps_challenge"`
	} `toml:"openai"`
	Telemetry struct {
		Enabled      bool              `toml:"enabled"`
		ServiceName  string            `toml:"service_name"`
		SampleRatio  float64           `toml:"sample_ratio"`
		OTLPEndpoint string            `toml:"otlp_endpoint"`
		OTLPHeaders  map[string]string `toml:"otlp_headers"`
		Prometheus   bool              `toml:"prometheus"`
		MetricsAddr  string            `toml:"metrics_addr"`
	} `toml:"telemetry"`
	// UI.React chose the interface before Go stopped serving a second one;
	// configurations written then must still start.
	UI struct {
		React *bool `toml:"react"`
	} `toml:"ui"`
	Teams struct {
		Enabled bool `toml:"enabled"`
	} `toml:"teams"`
	RateLimit struct {
		Enabled        bool     `toml:"enabled"`
		TrustedProxies []string `toml:"trusted_proxies"`
	} `toml:"rate_limit"`
}

// strings lists every string value with its key, for expansion.
func (r *raw) strings() []struct {
	key string
	v   *string
} {
	type field = struct {
		key string
		v   *string
	}
	d, f := &r.Storage.Data, &r.Storage.Files
	return []field{
		{"mode", &r.Mode}, {"base_url", &r.BaseURL}, {"log_level", &r.LogLevel},
		{"server.addr", &r.Server.Addr}, {"server.shutdown_drain", &r.Server.ShutdownDrain},
		{"server.cookie_namespace", &r.Server.CookieNamespace},
		{"site.name", &r.Site.Name}, {"site.description", &r.Site.Description},
		{"site.privacy_url", &r.Site.PrivacyURL}, {"site.terms_url", &r.Site.TermsURL}, {"site.icon", &r.Site.Icon},
		{"storage.data.backend", &d.Backend}, {"storage.data.path", &d.Path}, {"storage.data.url", &d.URL},
		{"storage.files.backend", &f.Backend}, {"storage.files.path", &f.Path},
		{"storage.files.bucket", &f.Bucket}, {"storage.files.endpoint", &f.Endpoint},
		{"storage.files.region", &f.Region}, {"storage.files.prefix", &f.Prefix},
		{"storage.files.access_key_id", &f.AccessKeyID}, {"storage.files.secret_access_key", &f.SecretAccessKey},
		{"auth.google.client_id", &r.Auth.Google.ClientID}, {"auth.google.client_secret", &r.Auth.Google.ClientSecret},
		{"openai.apps_challenge", &r.OpenAI.AppsChallenge},
		{"telemetry.service_name", &r.Telemetry.ServiceName}, {"telemetry.otlp_endpoint", &r.Telemetry.OTLPEndpoint},
		{"telemetry.metrics_addr", &r.Telemetry.MetricsAddr},
	}
}

// deployedOnly are the keys local mode rejects: the local service has no
// TCP listener, public URL, sign-in or site settings.
var deployedOnly = []string{
	"base_url", "log_level", "server", "site", "auth", "openai", "rate_limit",
}

// Parse validates data, the contents of the file at the absolute path.
func Parse(data []byte, path string, opts Options) (Config, error) {
	c, err := parse(data, path, opts)
	if err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	return c, nil
}

func parse(data []byte, path string, opts Options) (Config, error) {
	if !filepath.IsAbs(path) {
		return Config{}, errors.New("config path must be absolute")
	}
	var r raw
	md, err := toml.Decode(string(data), &r)
	if err != nil {
		return Config{}, err
	}
	if keys := md.Undecoded(); len(keys) > 0 {
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = k.String()
		}
		return Config{}, fmt.Errorf("unknown key %s; see the configuration reference in docs/storage.md", strings.Join(names, ", "))
	}
	lookup := opts.LookupEnv
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	for _, f := range r.strings() {
		v, err := expand(f.key, *f.v, lookup)
		if err != nil {
			return Config{}, err
		}
		*f.v = v
	}
	// Header values are strings too; map values are not addressable.
	for name, v := range r.Telemetry.OTLPHeaders {
		v, err := expand("telemetry.otlp_headers."+name, v, lookup)
		if err != nil {
			return Config{}, err
		}
		r.Telemetry.OTLPHeaders[name] = v
	}
	for i, v := range r.RateLimit.TrustedProxies {
		v, err := expand("rate_limit.trusted_proxies", v, lookup)
		if err != nil {
			return Config{}, err
		}
		r.RateLimit.TrustedProxies[i] = v
	}
	defined := func(key string) bool { return md.IsDefined(strings.Split(key, ".")...) }

	c := Config{Path: path, Mode: Mode(strings.TrimSpace(r.Mode))}
	if c.Mode == "" {
		c.Mode = opts.DefaultMode
	}
	switch c.Mode {
	case ModeLocal:
		for _, key := range deployedOnly {
			if defined(key) {
				return Config{}, fmt.Errorf("%s applies only to deployed mode; remove it from the local configuration", key)
			}
		}
		if r.Teams.Enabled {
			return Config{}, ErrLocalTeams
		}
	case ModeDeployed:
		if err := r.deployed(&c); err != nil {
			return Config{}, err
		}
	default:
		return Config{}, fmt.Errorf("mode %q must be local or deployed", c.Mode)
	}
	dir := filepath.Dir(path)
	if err := r.data(&c.Storage.Data, dir, defined); err != nil {
		return Config{}, err
	}
	if err := r.files(&c.Storage.Files, dir, defined); err != nil {
		return Config{}, err
	}
	if err := r.telemetry(&c.Telemetry, defined); err != nil {
		return Config{}, err
	}
	if r.UI.React != nil {
		c.Notes = append(c.Notes, "ui.react has no effect: Arto has one interface. Remove it from the configuration.")
	}
	c.Teams.Enabled = r.Teams.Enabled
	return c, nil
}

// ErrLocalTeams rejects teams.enabled = true in local mode.
var ErrLocalTeams = errors.New("teams.enabled = true applies only to deployed mode; local Arto is single-owner and has no teams: set enabled = false or remove [teams] from the local configuration")

func (r *raw) deployed(c *Config) error {
	c.BaseURL = strings.TrimRight(strings.TrimSpace(or(r.BaseURL, DefaultBaseURL)), "/")
	if err := checkHTTPURL("base_url", c.BaseURL, false); err != nil {
		return err
	}
	c.LogLevel = strings.ToLower(strings.TrimSpace(or(r.LogLevel, DefaultLogLevel)))
	if _, err := parseLevel(c.LogLevel); err != nil {
		return err
	}
	c.Server.Addr = strings.TrimSpace(or(r.Server.Addr, DefaultAddr))
	if drain := strings.TrimSpace(r.Server.ShutdownDrain); drain != "" {
		d, err := time.ParseDuration(drain)
		if err != nil || d < 0 {
			return fmt.Errorf("server.shutdown_drain %q must be a non-negative duration such as \"5s\"", r.Server.ShutdownDrain)
		}
		c.Server.ShutdownDrain = d
	}
	c.Server.CookieNamespace = r.Server.CookieNamespace
	if !validNamespace(c.Server.CookieNamespace) {
		return errors.New("server.cookie_namespace must contain at most 64 ASCII letters, digits, hyphens or underscores")
	}
	c.Site.Name = strings.TrimSpace(or(r.Site.Name, DefaultSiteName))
	c.Site.Description = strings.TrimSpace(r.Site.Description)
	for _, link := range []struct {
		key, v string
		to     *string
	}{
		{"site.privacy_url", r.Site.PrivacyURL, &c.Site.PrivacyURL},
		{"site.terms_url", r.Site.TermsURL, &c.Site.TermsURL},
	} {
		if *link.to = strings.TrimSpace(link.v); *link.to != "" {
			if err := checkHTTPURL(link.key, *link.to, false); err != nil {
				return err
			}
		}
	}
	c.Site.Icon = SiteIcon(strings.TrimSpace(or(r.Site.Icon, string(SiteIconStable))))
	if c.Site.Icon != SiteIconStable && c.Site.Icon != SiteIconDev {
		return fmt.Errorf("site.icon %q must be stable or dev", c.Site.Icon)
	}
	c.RateLimit.Enabled = r.RateLimit.Enabled
	for _, v := range r.RateLimit.TrustedProxies {
		p, err := parseProxy(strings.TrimSpace(v))
		if err != nil {
			return fmt.Errorf("rate_limit.trusted_proxies: %q must be an IP address or a range such as \"10.0.0.0/8\"", v)
		}
		c.RateLimit.TrustedProxies = append(c.RateLimit.TrustedProxies, p)
	}
	g := r.Auth.Google
	c.Auth.Google = Google{ClientID: strings.TrimSpace(g.ClientID), ClientSecret: NewSecret(strings.TrimSpace(g.ClientSecret))}
	if (c.Auth.Google.ClientID == "") != !c.Auth.Google.ClientSecret.IsSet() {
		return errors.New("auth.google.client_id and auth.google.client_secret must be set together")
	}
	c.OpenAI.AppsChallenge = strings.TrimSpace(r.OpenAI.AppsChallenge)
	return nil
}

func (r *raw) data(d *Data, dir string, defined func(string) bool) error {
	in := r.Storage.Data
	d.Backend = DataBackend(strings.TrimSpace(or(in.Backend, string(DataSQLite))))
	switch d.Backend {
	case DataSQLite:
		if err := only("storage.data", "sqlite", defined, "url", "max_conns"); err != nil {
			return err
		}
		p, err := resolve("storage.data.path", in.Path, DefaultSQLitePath, defined, dir)
		if err != nil {
			return err
		}
		d.Path = p
	case DataPostgres:
		if err := only("storage.data", "postgres", defined, "path"); err != nil {
			return err
		}
		u := strings.TrimSpace(in.URL)
		if u == "" {
			return errors.New(`storage.data.url is required for backend = "postgres": set it to a connection string, for example url = "${ARTO_DATABASE_URL}"`)
		}
		d.URL = NewSecret(u)
		d.MaxConns = DefaultMaxConns
		if defined("storage.data.max_conns") {
			d.MaxConns = in.MaxConns
		}
		if d.MaxConns < 2 {
			return fmt.Errorf("storage.data.max_conns %d must be at least 2", d.MaxConns)
		}
	default:
		return fmt.Errorf("storage.data.backend %q must be sqlite or postgres", d.Backend)
	}
	return nil
}

func (r *raw) files(f *Files, dir string, defined func(string) bool) error {
	in := r.Storage.Files
	f.Backend = FilesBackend(strings.TrimSpace(or(in.Backend, string(FilesFilesystem))))
	switch f.Backend {
	case FilesFilesystem:
		if err := only("storage.files", "filesystem", defined,
			"bucket", "endpoint", "region", "prefix", "access_key_id", "secret_access_key"); err != nil {
			return err
		}
		p, err := resolve("storage.files.path", in.Path, DefaultFilesPath, defined, dir)
		if err != nil {
			return err
		}
		f.Path = p
	case FilesS3:
		if err := only("storage.files", "s3", defined, "path"); err != nil {
			return err
		}
		f.Bucket = strings.TrimSpace(in.Bucket)
		if f.Bucket == "" {
			return errors.New(`storage.files.bucket is required for backend = "s3"`)
		}
		f.Endpoint = strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")
		if f.Endpoint == "" {
			return errors.New(`storage.files.endpoint is required for backend = "s3": an http(s) URL such as "https://s3.example.com"`)
		}
		if err := checkHTTPURL("storage.files.endpoint", f.Endpoint, true); err != nil {
			return err
		}
		f.Region = strings.TrimSpace(in.Region)
		f.Prefix = strings.TrimSpace(in.Prefix)
		if strings.HasPrefix(f.Prefix, "/") {
			return fmt.Errorf("storage.files.prefix %q must not start with /", f.Prefix)
		}
		f.AccessKeyID = NewSecret(strings.TrimSpace(in.AccessKeyID))
		f.SecretAccessKey = NewSecret(strings.TrimSpace(in.SecretAccessKey))
		if f.AccessKeyID.IsSet() != f.SecretAccessKey.IsSet() {
			return errors.New("storage.files.access_key_id and storage.files.secret_access_key must be set together")
		}
	case FilesMemory:
		if err := only("storage.files", "memory", defined,
			"path", "bucket", "endpoint", "region", "prefix", "access_key_id", "secret_access_key"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("storage.files.backend %q must be filesystem, s3 or memory", f.Backend)
	}
	return nil
}

func (r *raw) telemetry(t *Telemetry, defined func(string) bool) error {
	in := r.Telemetry
	t.Enabled, t.Prometheus = in.Enabled, in.Prometheus
	t.ServiceName = strings.TrimSpace(or(in.ServiceName, DefaultServiceName))
	t.SampleRatio = DefaultSampleRatio
	if defined("telemetry.sample_ratio") {
		t.SampleRatio = in.SampleRatio
	}
	if !(t.SampleRatio >= 0 && t.SampleRatio <= 1) {
		return fmt.Errorf("telemetry.sample_ratio %v must be between 0 and 1", in.SampleRatio)
	}
	t.OTLPEndpoint = strings.TrimRight(strings.TrimSpace(in.OTLPEndpoint), "/")
	if t.OTLPEndpoint != "" {
		if err := checkHTTPURL("telemetry.otlp_endpoint", t.OTLPEndpoint, false); err != nil {
			return err
		}
	}
	for name, v := range in.OTLPHeaders {
		if !validHeaderName(name) {
			return fmt.Errorf("telemetry.otlp_headers: %q is not a valid HTTP header name", name)
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("telemetry.otlp_headers.%s must not contain line breaks", name)
		}
		if t.OTLPHeaders == nil {
			t.OTLPHeaders = map[string]Secret{}
		}
		t.OTLPHeaders[name] = NewSecret(strings.TrimSpace(v))
	}
	if len(t.OTLPHeaders) > 0 && t.OTLPEndpoint == "" {
		return errors.New("telemetry.otlp_headers needs telemetry.otlp_endpoint")
	}
	t.MetricsAddr = strings.TrimSpace(or(in.MetricsAddr, DefaultMetricsAddr))
	if defined("telemetry.metrics_addr") && strings.TrimSpace(in.MetricsAddr) == "" {
		return errors.New("telemetry.metrics_addr must not be empty")
	}
	if t.Prometheus {
		if _, port, err := net.SplitHostPort(t.MetricsAddr); err != nil || port == "" {
			return fmt.Errorf("telemetry.metrics_addr %q must be host:port, for example %q", in.MetricsAddr, DefaultMetricsAddr)
		}
	}
	if t.Enabled && t.OTLPEndpoint == "" && !t.Prometheus {
		return errors.New("telemetry.enabled needs an exporter: set telemetry.otlp_endpoint, telemetry.prometheus = true, or both")
	}
	return nil
}

// validHeaderName reports whether s is an HTTP header name (an RFC 9110
// token).
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
			return false
		}
	}
	return true
}

// only rejects keys of table that the backend does not use.
func only(table, backend string, defined func(string) bool, keys ...string) error {
	for _, k := range keys {
		if defined(table + "." + k) {
			return fmt.Errorf("%s.%s does not apply to backend = %q; remove it", table, k, backend)
		}
	}
	return nil
}

// resolve returns the path set at key (fallback when omitted) as an
// absolute path, relative to dir.
func resolve(key, set, fallback string, defined func(string) bool, dir string) (string, error) {
	p := fallback
	if defined(key) {
		p = strings.TrimSpace(set)
	}
	if p == "" {
		return "", fmt.Errorf("%s must not be empty", key)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return filepath.Clean(p), nil
}

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// parseProxy reads an address or a CIDR range.
func parseProxy(s string) (netip.Prefix, error) {
	if ip, err := netip.ParseAddr(s); err == nil {
		ip = ip.Unmap()
		return netip.PrefixFrom(ip, ip.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	return p.Masked(), err
}

func validNamespace(s string) bool {
	if len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// checkHTTPURL reports whether v, the value of key, is an absolute http(s)
// URL without query, fragment or credentials (and, if hostOnly, path).
func checkHTTPURL(key, v string, hostOnly bool) error {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil || (hostOnly && u.Path != "") {
		if hostOnly {
			return fmt.Errorf("%s %q must be an absolute http(s) URL without path, query or credentials", key, v)
		}
		return fmt.Errorf("%s %q must be an absolute http(s) URL without query or fragment", key, v)
	}
	return nil
}

func parseLevel(s string) (slog.Level, error) {
	switch s {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("log_level %q must be debug, info, warn or error", s)
}

// SlogLevel returns LogLevel as a slog.Level (info if unset or invalid).
func (c Config) SlogLevel() slog.Level {
	l, err := parseLevel(c.LogLevel)
	if err != nil {
		return slog.LevelInfo
	}
	return l
}
