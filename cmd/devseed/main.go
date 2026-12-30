// Command devseed fills a development database with a dev admin, two personas
// and sample posts through the normal identity, posts and media services. It
// is not shipped in the container image.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"time"

	"github.com/flexdinesh/arto/internal/backends"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/posts"
)

// Dev admin credentials. Development only.
const (
	devEmail    = "dev@example.com"
	devPassword = "devpassword123"
	devName     = "Dev"
	devBaseURL  = "http://localhost:8080"
	devVia      = "devseed"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "devseed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("devseed", flag.ContinueOnError)
	dbURL := fs.String("database-url", os.Getenv("ARTO_DATABASE_URL"), "Postgres connection string (default env ARTO_DATABASE_URL; mise run seed passes this worktree's dev database)")
	filesDir := fs.String("files-dir", "", "image blob directory, the dev server's [storage.files] path (mise run seed passes this worktree's)")
	count := fs.Int("count", 60, "number of posts to create")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *count < 1 {
		return fmt.Errorf("count must be positive")
	}

	if *dbURL == "" {
		return fmt.Errorf("database-url is required")
	}
	if *filesDir == "" {
		return fmt.Errorf("files-dir is required")
	}
	// The dev server's storage: Postgres and a filesystem blob store. The
	// queue never starts: deletes never happen here.
	b, err := backends.Open(ctx, config.Storage{
		Data:  config.Data{Backend: config.DataPostgres, URL: config.NewSecret(*dbURL), MaxConns: config.DefaultMaxConns},
		Files: config.Files{Backend: config.FilesFilesystem, Path: *filesDir},
	}, nil)
	if err != nil {
		return err
	}
	defer b.Close(context.Background())
	db := b.DB
	// Seeding makes deployed accounts: the database must be (or become) deployed.
	if err := db.ClaimDeployed(ctx); err != nil {
		return err
	}

	// Spread publish times backwards from now so the feed spans several days.
	at := time.Now().Add(-time.Duration(*count) * 97 * time.Minute)
	clock := func() time.Time { return at }
	ids := identity.NewService(db, identity.Options{})
	postSvc := posts.NewService(db, b.Search, posts.Options{Now: clock})
	mediaSvc := media.NewService(db, media.Options{Now: clock, Blobs: b.Blobs, Jobs: b.Jobs})

	// The same onboarding the app's setup runs: a default persona.
	user, err := ensureDevUser(ctx, ids, onboarding.New(ids, postSvc))
	if err != nil {
		return err
	}
	for _, p := range personas {
		_, err := postSvc.CreatePersona(ctx, user.ID, p)
		if err != nil && !errors.Is(err, posts.ErrConflict) {
			return fmt.Errorf("create persona %s: %w", p.Handle, err)
		}
	}

	team, err := ids.InstallationTeam(ctx)
	if err != nil {
		return fmt.Errorf("installation team: %w", err)
	}
	owner := media.Owner{TeamID: team.ID, UserID: user.ID}
	img, _, err := mediaSvc.Upload(ctx, owner, media.UploadInput{Data: samplePNG(640, 360), Alt: "Gradient diagram placeholder", Filename: "gradient-diagram.png"})
	if err != nil {
		return fmt.Errorf("upload sample image: %w", err)
	}
	cover, _, err := mediaSvc.Upload(ctx, owner, media.UploadInput{Data: samplePNG(1600, 672), Alt: "Sample cover gradient", Filename: "sample-cover.png"})
	if err != nil {
		return fmt.Errorf("upload sample cover: %w", err)
	}

	for i := range *count {
		at = at.Add(97 * time.Minute)
		in := samples[i%len(samples)]
		in.Actor = posts.Actor{UserID: user.ID, TeamID: team.ID}
		in.Persona = personas[i%len(personas)].Handle
		in.Via = devVia
		if i >= len(samples) && in.Title != "" {
			in.Title = fmt.Sprintf("%s (part %d)", in.Title, i/len(samples)+1)
		}
		if i%7 == 3 {
			in.BodyMarkdown += fmt.Sprintf("\n\n![%s](%s)\n", img.Alt, img.Path())
		}
		if in.CoverImageURL == coverPlaceholder {
			in.CoverImageURL = cover.Path()
		}
		in.Status = posts.StatusPublished
		if i%11 == 10 {
			in.Status = posts.StatusDraft
		}
		if _, err := postSvc.Create(ctx, in); err != nil {
			return fmt.Errorf("create post %d: %w", i, err)
		}
	}
	fmt.Printf("seeded %d posts\n\n", *count)

	fmt.Printf("web app:  %s (mise run dev), sign in at /login; admin at /admin\n", devBaseURL)
	fmt.Printf("email:    %s\n", devEmail)
	fmt.Printf("password: %s\n", devPassword)
	fmt.Printf("\nMCP: %s/mcp uses OAuth. Connect your client in Settings > Connected apps.\n", devBaseURL)
	return nil
}

// ensureDevUser creates and onboards the dev admin on an empty database, or
// signs in as it when accounts already exist.
func ensureDevUser(ctx context.Context, ids *identity.Service, onb *onboarding.Service) (identity.User, error) {
	need, err := ids.NeedsSetup(ctx)
	if err != nil {
		return identity.User{}, err
	}
	if need {
		// Setup needs the setup token; a fresh one replaces any the app
		// issued, which setup would use up anyway.
		link, err := ids.ReissueSetupToken(ctx)
		if err != nil {
			return identity.User{}, fmt.Errorf("issue setup token: %w", err)
		}
		u, err := onb.Setup(ctx, identity.SetupInput{
			Email: devEmail, DisplayName: devName, Password: devPassword, SetupToken: link.Token,
			TeamName: "Dev team", TeamSlug: "dev",
		})
		if err != nil {
			return identity.User{}, fmt.Errorf("create dev admin: %w", err)
		}
		return u, nil
	}
	u, err := ids.Login(ctx, devEmail, devPassword)
	if errors.Is(err, identity.ErrInvalidCredentials) {
		return identity.User{}, fmt.Errorf("database already has accounts but %s / %s does not sign in; run `mise run db:reset` or seed another -db", devEmail, devPassword)
	}
	if err != nil {
		return identity.User{}, fmt.Errorf("sign in as dev admin: %w", err)
	}
	return u, nil
}

var personas = []posts.PersonaInput{
	{
		Handle: "explainer",
		Name:   "Explainer",
		Brief:  "Teaches through worked examples, step by step, code-first.",
	},
	{
		Handle: "philosopher",
		Name:   "Philosopher",
		Brief:  "Reflective essays on the why behind engineering choices, trade-offs and first principles.",
	},
}

// coverPlaceholder marks samples that get the uploaded sample cover.
const coverPlaceholder = "cover"

func samplePNG(w, h int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, color.RGBA{R: uint8(40 + x*120/w), G: uint8(60 + y*100/h), B: 160, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, m); err != nil {
		panic(err) // encoding an in-memory RGBA image cannot fail
	}
	return buf.Bytes()
}

//go:embed design.html
var sampleDesign string

var samples = []posts.CreateInput{
	{
		Title:   "Graceful shutdown for Go HTTP servers",
		Summary: "Stop accepting work, drain in-flight requests, then close resources — in that order.",
		BodyMarkdown: "Most shutdown bugs come from closing the database before handlers finish.\n\n" +
			"## The order that works\n\n1. Stop admission with `srv.Shutdown(ctx)`.\n2. Wait for workers.\n3. Close the store.\n\n" +
			"```go\nctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)\ndefer stop()\n\n<-ctx.Done()\nshutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)\ndefer cancel()\nif err := srv.Shutdown(shutdownCtx); err != nil {\n\tlog.Printf(\"shutdown: %v\", err)\n}\n```\n\n" +
			"> `Shutdown` does not wait for hijacked connections such as WebSockets.\n",
	},
	{
		Title:   "Build times after splitting the monorepo",
		Summary: "CI minutes per run by stage, before and after the split.",
		BodyMarkdown: "Splitting the repository in week three cut test time the most; lint barely moved.\n\n" +
			"```arto-chart\n" + `{
  "title": "CI minutes per run by stage",
  "description": "A full run fell from 22 to 13 minutes after the split; tests account for most of the drop.",
  "data": {"values": [
    {"week": "2026-09-07", "stage": "Build", "minutes": 6},
    {"week": "2026-09-07", "stage": "Test", "minutes": 14},
    {"week": "2026-09-07", "stage": "Lint", "minutes": 2},
    {"week": "2026-09-14", "stage": "Build", "minutes": 6},
    {"week": "2026-09-14", "stage": "Test", "minutes": 13},
    {"week": "2026-09-14", "stage": "Lint", "minutes": 2},
    {"week": "2026-09-21", "stage": "Build", "minutes": 5},
    {"week": "2026-09-21", "stage": "Test", "minutes": 7},
    {"week": "2026-09-21", "stage": "Lint", "minutes": 2},
    {"week": "2026-09-28", "stage": "Build", "minutes": 5},
    {"week": "2026-09-28", "stage": "Test", "minutes": 6},
    {"week": "2026-09-28", "stage": "Lint", "minutes": 2}
  ]},
  "mark": "bar",
  "encoding": {
    "x": {"field": "week", "type": "temporal", "title": "Week"},
    "y": {"field": "minutes", "type": "quantitative", "title": "Minutes per run"},
    "color": {"field": "stage", "type": "nominal", "title": "Stage"}
  }
}` + "\n```\n\nEach bar stacks the stages of one run; the table under the chart has the numbers.\n",
	},
	{
		Title:   "SQLite WAL mode in one table",
		Summary: "What changes when you switch journal_mode to WAL.",
		BodyMarkdown: "| Setting | Rollback journal | WAL |\n| --- | --- | --- |\n| Readers block writer | yes | no |\n| Writers block readers | yes | no |\n| Files | `db`, `db-journal` | `db`, `db-wal`, `db-shm` |\n\n" +
			"```sql\nPRAGMA journal_mode = WAL;\nPRAGMA synchronous = NORMAL;\n```\n\nCheckpoint behaviour matters for long-running readers.[^1]\n\n[^1]: See the SQLite WAL documentation.\n",
	},
	{
		Title: "TypeScript satisfies",
		BodyMarkdown: "TIL `satisfies` keeps literal types while still checking the shape:\n\n" +
			"```ts\nconst routes = {\n  home: \"/\",\n  post: \"/p/:id\",\n} satisfies Record<string, string>;\n\ntype Home = typeof routes.home; // \"/\"\n```\n",
	},
	{
		Title:   "Release checklist for v0.4",
		Summary: "Tasks before tagging the next release.",
		BodyMarkdown: "- [x] Changelog updated\n- [x] Migrations reviewed\n- [ ] Docker image smoke-tested\n- [ ] Tag pushed\n\n" +
			"```bash\ngit tag -s v0.4.0 -m \"v0.4.0\"\ngit push origin v0.4.0\n```\n",
	},
	{
		Title:   "Why our FTS queries quote every term",
		Summary: "User input is not FTS5 syntax. Treat it as data.",
		BodyMarkdown: "A stray `\"` or `NEAR(` in a search box turns into a syntax error — or worse, a different query.\n\n" +
			"```diff\n- WHERE posts_fts MATCH ?   -- raw user input\n+ WHERE posts_fts MATCH ?   -- \"term1\"* AND \"term2\"*\n```\n\nQuote, prefix, and join with `AND`.\n",
	},
	{
		Title:   "Kubernetes probes for single-replica stateful apps",
		Summary: "Readiness, liveness and startup probes do different jobs.",
		BodyMarkdown: "Use a **startupProbe** for slow migrations, a **readinessProbe** to stop traffic during shutdown, and keep the **livenessProbe** dumb.\n\n" +
			"```yaml\nstartupProbe:\n  httpGet: { path: /readyz, port: http }\n  failureThreshold: 30\nlivenessProbe:\n  httpGet: { path: /healthz, port: http }\n```\n",
	},
	{
		Title:         "How a post travels from agent to reader",
		Summary:       "The request path through MCP, the posts service and the renderer, drawn as diagrams.",
		CoverImageURL: coverPlaceholder,
		BodyMarkdown: "An agent never touches the database. Every write goes through the same service the admin uses.\n\n" +
			"## The write path\n\n```mermaid\nflowchart LR\n  A[Agent] -->|create_artifact| M[MCP server]\n  M --> S[posts.Service]\n  S --> V{Valid?}\n  V -->|no| E[ValidationError]\n  V -->|yes| R[markdown.Render]\n  R --> D[(SQLite)]\n```\n\n" +
			"### Validation first\n\nTitles, summaries and image URLs are checked before anything renders.\n\n" +
			"## The read path\n\n```mermaid\nsequenceDiagram\n  participant B as Browser\n  participant W as web.Handler\n  participant S as posts.Service\n  B->>W: GET /p/{slug}--{id}\n  W->>S: GetPublic(id)\n  S-->>W: Post (pre-rendered HTML)\n  W-->>B: 200 text/html\n```\n\n" +
			"### Why render at write time\n\nReads are hot and writes are rare, so the HTML is stored next to the markdown.\n\n" +
			"```go\nrendered, err := markdown.Render(in.BodyMarkdown)\nif err != nil {\n\treturn Post{}, fmt.Errorf(\"render: %w\", err)\n}\n```\n",
	},
	{
		Title:   "Profiling allocations with pprof",
		Summary: "Find the hot allocation site before rewriting anything.",
		BodyMarkdown: "```bash\ngo test -run=^$ -bench=BenchmarkRender -benchmem -memprofile=mem.out ./internal/markdown\ngo tool pprof -top -sample_index=alloc_space mem.out\n```\n\n" +
			"Look at `alloc_space` for churn and `inuse_space` for retention. They answer different questions.\n",
	},
	{
		Title:   "Render at write time, in five slides",
		Summary: "How Arto serves 1,000 readers from one Markdown render and keeps the HTML current.",
		Format:  posts.FormatSlides,
		BodyMarkdown: "# One post, 1,000 readers\n\nHow many times should Arto render the Markdown?\n\n---\n\n" +
			"## Render once on save\n\n```mermaid\nflowchart LR\n  M[Markdown] --> R[Render and sanitize]\n  R --> H[HTML]\n  H --> D[(Saved post)]\n  M --> D\n```\n\n---\n\n" +
			"## Every reader gets the saved HTML\n\n- Check who can read the post.\n- Load the HTML alongside the title.\n- Serve the page without parsing Markdown or redrawing diagrams.\n\n---\n\n" +
			"## Rebuild stale pages at startup\n\n```sql\n-- $1 is the new renderer version\nSELECT id, body_markdown\nFROM posts\nWHERE render_version < $1\n  AND format = 'page';\n```\n\n---\n\n" +
			"## The 1,001st reader\n\n> Render when the source or the renderer changes. A new reader changes neither.\n",
	},
	{
		Title:        "Hut booking redesign",
		Summary:      "Booking a mountain hut from a phone on the trail, with two ways to find one.",
		Format:       posts.FormatDesign,
		ArtifactHTML: sampleDesign,
		BodyMarkdown: "Two ways to find a hut: a list sorted by free beds, or a map of the route. Pick one.\n\n" +
			"## Decide\n\n- **A: List first** compares beds at a glance.\n- **B: Map first** shows the distance between huts.\n",
	},
}
