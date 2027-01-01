package config

import (
	"bytes"
	"log/slog"
	"net/netip"

	"github.com/BurntSushi/toml"
)

// view is the resolved configuration as TOML. Secrets encode through
// Secret.MarshalText, so they print as "[redacted]".
type view struct {
	Mode     Mode   `toml:"mode"`
	BaseURL  string `toml:"base_url,omitempty"`
	LogLevel string `toml:"log_level,omitempty"`
	Server   struct {
		Addr            string `toml:"addr,omitempty"`
		ShutdownDrain   string `toml:"shutdown_drain,omitempty"`
		CookieNamespace string `toml:"cookie_namespace,omitempty"`
	} `toml:"server,omitempty"`
	Site struct {
		Name        string   `toml:"name,omitempty"`
		Description string   `toml:"description,omitempty"`
		PrivacyURL  string   `toml:"privacy_url,omitempty"`
		TermsURL    string   `toml:"terms_url,omitempty"`
		Icon        SiteIcon `toml:"icon,omitempty"`
	} `toml:"site,omitempty"`
	Storage struct {
		Data struct {
			Backend  DataBackend `toml:"backend"`
			Path     string      `toml:"path,omitempty"`
			URL      *Secret     `toml:"url,omitempty"`
			MaxConns *int        `toml:"max_conns,omitempty"`
		} `toml:"data"`
		Files struct {
			Backend         FilesBackend `toml:"backend"`
			Path            string       `toml:"path,omitempty"`
			Bucket          string       `toml:"bucket,omitempty"`
			Endpoint        string       `toml:"endpoint,omitempty"`
			Region          string       `toml:"region,omitempty"`
			Prefix          string       `toml:"prefix,omitempty"`
			AccessKeyID     *Secret      `toml:"access_key_id,omitempty"`
			SecretAccessKey *Secret      `toml:"secret_access_key,omitempty"`
		} `toml:"files"`
	} `toml:"storage"`
	Auth struct {
		Google struct {
			ClientID     string  `toml:"client_id,omitempty"`
			ClientSecret *Secret `toml:"client_secret,omitempty"`
		} `toml:"google,omitempty"`
	} `toml:"auth,omitempty"`
	OpenAI struct {
		AppsChallenge string `toml:"apps_challenge,omitempty"`
	} `toml:"openai,omitempty"`
	Telemetry struct {
		Enabled      bool              `toml:"enabled"`
		ServiceName  string            `toml:"service_name"`
		SampleRatio  float64           `toml:"sample_ratio"`
		OTLPEndpoint string            `toml:"otlp_endpoint,omitempty"`
		OTLPHeaders  map[string]Secret `toml:"otlp_headers,omitempty"`
		Prometheus   bool              `toml:"prometheus"`
		MetricsAddr  string            `toml:"metrics_addr"`
	} `toml:"telemetry"`
	Teams struct {
		Enabled bool `toml:"enabled"`
	} `toml:"teams"`
	RateLimit *rateLimitView `toml:"rate_limit,omitempty"`
}

type rateLimitView struct {
	Enabled        bool           `toml:"enabled"`
	TrustedProxies []netip.Prefix `toml:"trusted_proxies,omitempty"`
}

func secret(s Secret) *Secret {
	if !s.IsSet() {
		return nil
	}
	return &s
}

// Redacted returns the resolved configuration as TOML, with defaults
// applied, paths absolute and every secret replaced by "[redacted]".
func (c Config) Redacted() string {
	var v view
	v.Mode, v.BaseURL, v.LogLevel = c.Mode, c.BaseURL, c.LogLevel
	v.Server.Addr, v.Server.CookieNamespace = c.Server.Addr, c.Server.CookieNamespace
	if c.Mode == ModeDeployed {
		v.Server.ShutdownDrain = c.Server.ShutdownDrain.String()
		v.RateLimit = &rateLimitView{Enabled: c.RateLimit.Enabled, TrustedProxies: c.RateLimit.TrustedProxies}
	}
	v.Site.Name, v.Site.Description = c.Site.Name, c.Site.Description
	v.Site.PrivacyURL, v.Site.TermsURL = c.Site.PrivacyURL, c.Site.TermsURL
	v.Site.Icon = c.Site.Icon
	d, f := c.Storage.Data, c.Storage.Files
	v.Storage.Data.Backend, v.Storage.Data.Path, v.Storage.Data.URL = d.Backend, d.Path, secret(d.URL)
	if d.MaxConns != 0 {
		v.Storage.Data.MaxConns = &d.MaxConns
	}
	vf := &v.Storage.Files
	vf.Backend, vf.Path, vf.Bucket, vf.Endpoint, vf.Region, vf.Prefix = f.Backend, f.Path, f.Bucket, f.Endpoint, f.Region, f.Prefix
	vf.AccessKeyID, vf.SecretAccessKey = secret(f.AccessKeyID), secret(f.SecretAccessKey)
	v.Auth.Google.ClientID, v.Auth.Google.ClientSecret = c.Auth.Google.ClientID, secret(c.Auth.Google.ClientSecret)
	v.OpenAI.AppsChallenge = c.OpenAI.AppsChallenge
	t := c.Telemetry
	vt := &v.Telemetry
	vt.Enabled, vt.ServiceName, vt.SampleRatio, vt.OTLPEndpoint = t.Enabled, t.ServiceName, t.SampleRatio, t.OTLPEndpoint
	vt.OTLPHeaders, vt.Prometheus, vt.MetricsAddr = t.OTLPHeaders, t.Prometheus, t.MetricsAddr
	v.Teams.Enabled = c.Teams.Enabled
	var b bytes.Buffer
	enc := toml.NewEncoder(&b)
	enc.Indent = ""
	if err := enc.Encode(v); err != nil {
		// Every field is a string, integer or text marshaler.
		return "# encode configuration: " + err.Error() + "\n"
	}
	return b.String()
}

// String returns Redacted, so printing a Config never shows a secret.
func (c Config) String() string { return c.Redacted() }

// LogValue logs the redacted configuration.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.Redacted()) }
