// Package mcpserver exposes artifacts and media over the Model Context Protocol.
package mcpserver

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
)

const (
	artifactFormats = `Arto supports "page" (default, rich text with embedded components), "markdown" (Markdown document), "mermaid" (diagram), "slides" (slide deck), "html" (full-page HTML), "design" (design preview of a UI you plan to build), "txt" (plain text file), "log" (static log snapshot), "json" (one lossless JSON value), "csv" (CSV sheet) and "image" (standalone image).`

	baseInstructions = `Published artifacts with visibility link open for anyone with the link and are listed nowhere.
You write as one of the user's personas; each has a brief that sets its voice and focus.
Workflow:
1. list_personas; pick the persona whose brief fits the topic. Write in its voice, following its brief.
2. Read the artifact guide once (get_artifact_guide tool or arto://guide resource).
3. For embedded images, call upload_image (base64 and alt) and paste the returned Markdown. For a standalone image, use format "image" with file and alt_text.
4. create_artifact with persona = the chosen handle; status "draft" for review, default "published"; omit visibility (user default). Verify the url (admin_url for drafts).
To edit: get_artifact, then update_artifact with expected_version = the version you read, plus an edit_note.
Formatting: the title is the h1, so body headings start at ##. Fenced code blocks always carry a
language tag. Raw HTML outside component fences is stripped. Use versioned arto-interactive JSON fences for self-contained HTML/CSS/JS, arto-svg fences for animated SVG and arto-chart fences for data charts; read the guide for their fields (interactive and SVG need fallback_markdown) and limits.
Components initialize automatically; SVG loops have no controls and honor reduced motion. Theme components with the guide's theme variables and SVG palette so they read in light and dark. SVG uploads support declarative animation, not scripts or external resources. Images must be uploaded /media/ paths or http(s) URLs. Keep a 1-2 sentence summary for library rows and link previews.
For one diagram, use format "mermaid" with unfenced Mermaid source in body_markdown. Check it with check_artifact. Readers can download the original .mmd including comments.
For a Markdown document with Preview and Source views, set format "markdown". Its leading h1 supplies the title when title is omitted. Run check_artifact before writing, and fix errors it returns. Raw HTML is rejected and arto-* fences render as code.
For a full-page HTML artifact, set format "html", provide artifact_html as a complete HTML document and keep body_markdown as a readable explanation. HTTPS libraries/assets and public API requests are allowed, subject to browser CORS; no proxy, secrets, saved state or app access is provided. Read the guide's HTML artifacts section for the optional versioned CSS kit and sandbox restrictions. In the user's library an artifact fills its page beside its explanation, and opens alone in focus. Use page/slides with component fences for self-contained sections. To let the user review a design before you build it, set format "design": one responsive HTML document in artifact_html whose screens are elements tagged data-screen="Name" (alternatives add data-option="A: Name"). Arto shows each at phone, tablet and desktop width in light and dark, on any device. Read the guide's Design previews section, share the url, and update the same artifact as the design changes.`

	// requestOverhead covers the JSON-RPC envelope and other upload_image
	// fields around the base64 payload.
	requestOverhead = 64 << 10
)

// Options configures the MCP server.
type Options struct {
	// Posts and Media are required.
	Posts *posts.Service
	Media *media.Service
	// OAuthTokens verifies OAuth access tokens. Required by New.
	OAuthTokens auth.TokenVerifier
	// ResourceMetadataURL advertises OAuth discovery in bearer challenges.
	ResourceMetadataURL string
	// BaseURL is the public site origin, e.g. https://blog.example.com. It
	// builds absolute URLs and is an allowed Host/Origin for HTTP requests.
	BaseURL string
	// SiteDescription is the operator's description of the site (what it
	// covers, for whom). It appears in the instructions and the artifact guide.
	SiteDescription string
	// Teams is set while [teams] is enabled: reads then cover teammates'
	// published team and link artifacts, visibility accepts team and
	// list_personas names the connection's team, read from Teams. Nil is
	// teams off.
	Teams   Teams
	Version string
	Logger  *slog.Logger
}

// Teams reads a user's membership of the connection's team.
type Teams interface {
	MembershipByTeam(ctx context.Context, userID, teamID string) (identity.Membership, error)
}

// New returns the streamable HTTP MCP handler (stateless, JSON responses).
// Mount it at /mcp. Every request needs a bearer token with the mcp
// scope (Authorization: Bearer); tools act for the token's user in its
// connection's team.
func New(opts Options) http.Handler {
	opts = opts.withDefaults()
	if opts.OAuthTokens == nil {
		panic("mcpserver: Options.OAuthTokens is required")
	}
	srv := NewServer(opts)
	h := streamable(srv, opts.Logger, opts.Media.MaxBytes())
	requireToken := auth.RequireBearerToken(opts.OAuthTokens, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: opts.ResourceMetadataURL,
		Scopes:              []string{identity.ScopeMCP},
	})
	return hostGuard{next: requireToken(h), publicHost: hostname(opts.BaseURL)}
}

// Callers of streamable guard the HTTP host before reaching the SDK.
func streamable(s *mcp.Server, logger *slog.Logger, maxImageBytes int64) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		Logger:                       sdkLogger(logger),
		DisableLocalhostProtection:   true,
		MaxRequestBodyBytes:          maxRequestBodyBytes(maxImageBytes),
		PropagateRequestCancellation: true,
	})
}

// JSON escaping can expand one source byte (for example '<') to six bytes.
// Keep full-size source plus explanation accepted even with a small image cap.
func maxRequestBodyBytes(maxImageBytes int64) int64 {
	image := int64(base64.StdEncoding.EncodedLen(int(maxImageBytes))) + requestOverhead
	post := int64(6*(posts.MaxArtifactHTMLBytes+posts.MaxBodyRunes+posts.MaxTitleRunes+posts.MaxSummaryRunes+posts.MaxEditNoteRunes)) + requestOverhead
	return max(image, post)
}

// NewServer returns the MCP server with all tools and resources registered.
func NewServer(opts Options) *mcp.Server {
	return hostedServer(opts, func(_ context.Context, extra *mcp.RequestExtra) (agentops.Caller, error) {
		return caller(extra)
	})
}

// hostedServer builds the hosted tools acting for the caller resolve returns.
func hostedServer(opts Options, resolve resolveCaller) *mcp.Server {
	opts = opts.withDefaults()
	var teamOf func(context.Context, string, string) (agentops.TeamRef, error)
	if opts.Teams != nil {
		teamOf = func(ctx context.Context, userID, teamID string) (agentops.TeamRef, error) {
			m, err := opts.Teams.MembershipByTeam(ctx, userID, teamID)
			if err != nil {
				return agentops.TeamRef{}, err
			}
			return agentops.TeamRef{Slug: m.Team.Slug, Name: m.Team.Name}, nil
		}
	}
	ops := agentops.New(agentops.Options{
		Posts:           opts.Posts,
		Media:           opts.Media,
		Links:           agentops.HostedLinks(opts.BaseURL),
		SiteDescription: opts.SiteDescription,
		TeamOf:          teamOf,
		Logger:          opts.Logger,
	})
	return newServer(ops, opts.Version, instructions(opts.SiteDescription, ops.TeamsEnabled()), opts.Logger, resolve, false)
}

func newServer(ops *agentops.Service, version, instructions string, logger *slog.Logger, resolve resolveCaller, local bool) *mcp.Server {
	siteGuide := ops.GetPostingGuide()
	s := mcp.NewServer(&mcp.Implementation{
		Name:    "arto",
		Title:   "Arto",
		Version: version,
	}, &mcp.ServerOptions{
		Instructions: instructions,
		Logger:       sdkLogger(logger),
	})
	s.AddReceivingMiddleware(legacyToolNames, fileToolGuards)
	s.AddResource(&mcp.Resource{
		URI:         agentops.GuideURI,
		Name:        "artifact-guide",
		Title:       "Arto artifact guide",
		Description: "How to choose an Arto artifact format and create, illustrate, or edit an artifact.",
		MIMEType:    "text/markdown",
		Size:        int64(len(siteGuide)),
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI: req.Params.URI, MIMEType: "text/markdown", Text: siteGuide,
		}}}, nil
	})
	t := &tools{ops: ops, caller: resolve, local: local, teams: ops.TeamsEnabled()}
	t.register(s)
	return s
}

// teamsInstructions extends the first instructions line while teams are on.
const teamsInstructions = ` This connection acts as the user in one team (list_personas names it). Visibility "team" shows a published artifact to every member of that team. list_artifacts and get_artifact include teammates' published team and link artifacts with author and mine: false; update_artifact changes only the user's own (mine: true).`

// instructions leads with the artifact formats, followed by any site
// description. Team reads appear only while teams are on.
func instructions(description string, teams bool) string {
	intro := artifactFormats + "\n"
	if description != "" {
		intro += "About this site: " + oneLine(description) + "\nEvery artifact should fit the site.\n"
	}
	if !teams {
		return intro + baseInstructions
	}
	first, rest, _ := strings.Cut(baseInstructions, "\n")
	return intro + first + teamsInstructions + "\n" + rest
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// sdkLogger drops the SDK's per-request info logs (stateless mode connects a
// session for every request) while keeping its warnings and errors.
func sdkLogger(l *slog.Logger) *slog.Logger {
	return slog.New(minLevelHandler{Handler: l.Handler(), min: slog.LevelWarn})
}

type minLevelHandler struct {
	slog.Handler
	min slog.Level
}

func (h minLevelHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= h.min && h.Handler.Enabled(ctx, level)
}

func (h minLevelHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return minLevelHandler{Handler: h.Handler.WithAttrs(attrs), min: h.min}
}

func (h minLevelHandler) WithGroup(name string) slog.Handler {
	return minLevelHandler{Handler: h.Handler.WithGroup(name), min: h.min}
}

func (o Options) withDefaults() Options {
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Version == "" {
		o.Version = "dev"
	}
	return o
}

// hostGuard implements the MCP transport's DNS-rebinding protection:
//   - A request accepted on a loopback address must name a loopback host or
//     the public BaseURL host. (The SDK's built-in check allows only loopback
//     hosts, which rejects reverse proxies, sidecars and tunnels that forward
//     the public Host header over 127.0.0.1.)
//   - A request with an Origin header must come from a loopback or BaseURL
//     origin. Non-browser agents send no Origin and are not affected.
//
// Requests to a non-loopback listener address (pod IP, service, ingress) are
// otherwise accepted with any Host, so in-cluster agents may use internal DNS.
type hostGuard struct {
	next       http.Handler
	publicHost string
}

func (g hostGuard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && local != nil &&
		isLoopback(hostname(local.String())) && !g.allowed(hostname(r.Host)) {
		http.Error(w, "Forbidden: invalid Host header", http.StatusForbidden)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !g.allowed(u.Hostname()) {
			http.Error(w, "Forbidden: invalid Origin header", http.StatusForbidden)
			return
		}
	}
	g.next.ServeHTTP(w, r)
}

func (g hostGuard) allowed(host string) bool {
	return isLoopback(host) || (host != "" && strings.EqualFold(host, g.publicHost))
}

// hostname returns the host of a URL, host:port or bare host, without
// brackets or port.
func hostname(s string) string {
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		return u.Hostname()
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		return h
	}
	return strings.Trim(s, "[]")
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}
