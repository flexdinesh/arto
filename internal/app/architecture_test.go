package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/flexdinesh/arto"

// roles classifies every package (e2e has only tests). A new package must be added
// here with an explicit role before the guard passes.
var roles = map[string]string{
	"cmd/arto":                 "entry",
	"cmd/devseed":              "entry",
	"cmd/devui":                "entry",
	"internal/app":             "composition",
	"internal/backends":        "storage",
	"internal/agentops":        "application",
	"internal/agentsetup":      "agent setup",
	"internal/onboarding":      "application",
	"internal/server":          "adapter",
	"internal/desktopnotify":   "native notification delivery",
	"internal/localnotify":     "application",
	"internal/localinstall":    "release installation",
	"internal/localservice":    "launcher",
	"internal/localskills":     "installer",
	"internal/releaseartifact": "release format",
	"internal/config":          "domain",
	"internal/store":           "storage",
	"internal/jobs":            "storage",
	"internal/store/storetest": "testsupport",
	"internal/telemetry":       "observability",
	"internal/testkit":         "testsupport",
	"internal/markdown":        "domain",
	"internal/postcomponent":   "domain",
	"internal/svgimage":        "domain",
	"internal/artifactimage":   "domain",
	"internal/chart":           "domain",
	"internal/design":          "domain",
	"internal/diagram":         "domain",
	"internal/posts":           "domain",
	"internal/media":           "domain",
	"internal/identity":        "domain",
	"internal/notify":          "domain",
	"internal/webpush":         "adapter",
	"internal/authn":           "adapter",
	"internal/account":         "adapter",
	"internal/ui":              "adapter",
	"internal/web":             "adapter",
	"internal/admin":           "adapter",
	"internal/google":          "adapter",
	"internal/mcpserver":       "adapter",
	"internal/oauthserver":     "adapter",
	"internal/ogimage":         "domain",
	"internal/appicon":         "domain",
	"internal/linkpreview":     "domain",
	"internal/textdiff":        "domain",
	"internal/blob":            "domain",
	"internal/blob/blobtest":   "testsupport",
	"internal/blob/s3test":     "testsupport",
	"e2e":                      "e2e",
}

type pkgInfo struct {
	ImportPath   string
	Imports      []string // direct
	Deps         []string // transitive
	TestImports  []string // direct, in-package tests
	XTestImports []string // direct, external tests
}

func listPackages(t *testing.T) map[string]pkgInfo {
	t.Helper()
	cmd := exec.Command("go", "list", "-json=ImportPath,Imports,Deps,TestImports,XTestImports",
		module+"/cmd/...", module+"/internal/...", module+"/e2e/...")
	cmd.Dir = "../.."
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	pkgs := map[string]pkgInfo{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p pkgInfo
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("decode go list: %v", err)
		}
		pkgs[strings.TrimPrefix(p.ImportPath, module+"/")] = p
	}
	return pkgs
}

func TestArchitecture(t *testing.T) {
	pkgs := listPackages(t)

	for rel := range roles {
		if _, ok := pkgs[rel]; !ok {
			t.Errorf("classified package %s no longer exists; update roles", rel)
		}
	}

	internal := func(rel string) string { return module + "/" + rel }
	forbid := func(rel string, banned ...string) {
		t.Helper()
		p := pkgs[rel]
		for _, dep := range p.Deps {
			for _, b := range banned {
				if dep == b || strings.HasPrefix(dep, b+"/") {
					t.Errorf("%s must not depend on %s (via %s)", rel, b, dep)
				}
			}
		}
	}

	// forbidOwn rejects banned among the direct imports of rel and of every
	// arto package it depends on: for a ban on what arto code itself does
	// (rendering HTML) that third-party libraries may still pull in
	// (gocloud.dev's gRPC dependency links html/template).
	forbidOwn := func(rel string, banned string) {
		t.Helper()
		for _, dep := range append([]string{internal(rel)}, pkgs[rel].Deps...) {
			own, ok := strings.CutPrefix(dep, module+"/")
			if ok && slices.Contains(pkgs[own].Imports, banned) {
				t.Errorf("%s must not depend on %s (imported by %s)", rel, banned, dep)
			}
		}
	}

	adapters := []string{internal("internal/web"), internal("internal/admin"), internal("internal/mcpserver"),
		internal("internal/account"), internal("internal/oauthserver"), internal("internal/authn"), internal("internal/app")}
	mcpSDK := "github.com/modelcontextprotocol/go-sdk"
	pgx := "github.com/jackc/pgx"
	sqlite := "modernc.org/sqlite"
	// Domain, storage and application code records through the
	// OpenTelemetry API's globals, never through internal/telemetry, which
	// alone imports the SDK (testOwners; ADR 0031).
	telemetry := internal("internal/telemetry")

	for rel, p := range pkgs {
		role, ok := roles[rel]
		if !ok {
			t.Errorf("package %s has no architectural role; add it to roles", rel)
			continue
		}
		// Production code never depends on test support.
		if role != "testsupport" {
			for _, dep := range p.Deps {
				if roles[strings.TrimPrefix(dep, module+"/")] == "testsupport" {
					t.Errorf("%s depends on test-only package %s", rel, dep)
				}
			}
		}
		switch role {
		case "launcher", "installer", "release format", "agent setup":
			for dep := range roles {
				// The release format renders each identity's desktop icon
				// with appicon, a leaf that imports no arto package.
				if dep != rel && (role != "release format" || dep != "internal/appicon") {
					forbid(rel, internal(dep))
				}
			}
		case "release installation":
			allowed := []string{"internal/agentsetup", "internal/config", "internal/localservice", "internal/localskills", "internal/releaseartifact", "internal/store"}
			for _, imp := range p.Imports {
				dep, ok := strings.CutPrefix(imp, module+"/")
				if ok && !slices.Contains(allowed, dep) {
					t.Errorf("release installation %s imports %s; allowed: %v", rel, imp, allowed)
				}
			}
		case "domain", "storage":
			forbid(rel, slices.Concat([]string{mcpSDK, internal("internal/ui"), telemetry}, adapters)...)
			forbidOwn(rel, "html/template")
		case "application":
			// Application operations compose domain services for several
			// drivers; they know no transport.
			forbid(rel, slices.Concat([]string{mcpSDK, internal("internal/ui"), telemetry}, adapters)...)
			forbidOwn(rel, "html/template")
			if slices.Contains(p.Imports, "net/http") {
				t.Errorf("application %s imports net/http", rel)
			}
		case "adapter":
			// Adapters reach storage only through domain services.
			for _, imp := range p.Imports {
				if imp == internal("internal/store") || strings.HasPrefix(imp, pgx+"/") || imp == "database/sql" {
					t.Errorf("adapter %s imports %s directly", rel, imp)
				}
			}
		}
	}

	// Driver imports stay in store, apart from storetest's Postgres admin
	// pool. Only the test helpers storetest (Postgres) and s3test (S3) start
	// containers. River (and its otelriver middleware) stays behind
	// internal/jobs; gocloud.dev behind internal/blob; the AWS SDK behind
	// internal/blob and s3test. Each OpenTelemetry instrumentation library
	// stays with what it instruments: otelsql in store, otelhttp in
	// telemetry (app wraps its handlers with telemetry.Handler). The SDK, its
	// exporters and the Prometheus client stay in telemetry (gocloud.dev
	// links the SDK transitively, so this checks direct imports).
	testOwners := map[string][]string{
		"go.opentelemetry.io/otel/sdk":                                  {"internal/telemetry"},
		"go.opentelemetry.io/otel/exporters":                            {"internal/telemetry"},
		"github.com/prometheus/client_golang":                           {"internal/telemetry"},
		"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp": {"internal/telemetry"},
		"github.com/XSAM/otelsql":                                       {"internal/store"},
		"github.com/riverqueue":                                         {"internal/jobs"},
		pgx:                                                             {"internal/store", "internal/store/storetest"},
		"github.com/testcontainers/testcontainers-go":                   {"internal/store/storetest", "internal/blob/s3test"},
		"gocloud.dev":                                                   {"internal/blob"},
		"github.com/aws/aws-sdk-go-v2":                                  {"internal/blob", "internal/blob/s3test"},
		sqlite:                                                          {"internal/store"},
	}
	for rel, p := range pkgs {
		for _, imp := range slices.Concat(p.Imports, p.TestImports, p.XTestImports) {
			for lib, owners := range testOwners {
				if (imp == lib || strings.HasPrefix(imp, lib+"/")) && !slices.Contains(owners, rel) {
					t.Errorf("%s imports %s; only %v may", rel, imp, owners)
				}
			}
		}
	}

	// River's schema lives in arto's migration sequences; River's own
	// migrator never runs (AGENTS.md, River schema upgrades).
	for rel, p := range pkgs {
		for _, imp := range slices.Concat(p.Imports, p.TestImports, p.XTestImports) {
			if imp == "github.com/riverqueue/river/rivermigrate" {
				t.Errorf("%s imports %s; River migrations are exported into internal/store's sequences instead", rel, imp)
			}
		}
	}

	// The e2e suite drives the built binary from outside: of arto it may
	// use only the test database and S3 servers.
	if p, ok := pkgs["e2e"]; ok {
		for _, imp := range slices.Concat(p.TestImports, p.XTestImports) {
			if strings.HasPrefix(imp, module+"/") && imp != internal("internal/store/storetest") && imp != internal("internal/blob/s3test") {
				t.Errorf("e2e imports %s; it may use only internal/store/storetest and internal/blob/s3test", imp)
			}
		}
	}

	// Domain logic (other than media's file-serving handler) stays transport-free.
	// blob only links net/http through its S3 driver, an HTTP client; store
	// and what builds on it only through the OpenTelemetry API (otelsql,
	// otelriver), whose propagation package names http.Header.
	for _, rel := range []string{"internal/markdown", "internal/chart", "internal/design", "internal/diagram", "internal/ogimage", "internal/appicon", "internal/textdiff", "internal/config"} {
		forbid(rel, "net/http")
	}
	for _, rel := range []string{"internal/blob", "internal/store", "internal/posts", "internal/linkpreview", "internal/identity", "internal/notify"} {
		forbidOwn(rel, "net/http")
	}
	// Adapters do not reuse each other's behavior.
	// authn is the shared HTTP layer under them: it knows identity, not pages.
	browserAdapters := []string{"internal/web", "internal/admin", "internal/account", "internal/mcpserver"}
	for _, a := range browserAdapters {
		for _, b := range browserAdapters {
			if a != b {
				forbid(a, internal(b))
			}
		}
	}
	forbid("internal/mcpserver", internal("internal/ui"))
	forbid("internal/authn", internal("internal/web"), internal("internal/admin"), internal("internal/mcpserver"),
		internal("internal/account"), internal("internal/oauthserver"), internal("internal/ui"), "html/template")
	for _, adapter := range browserAdapters {
		forbid(adapter, internal("internal/oauthserver"))
		forbid("internal/oauthserver", internal(adapter))
	}

	// The Google client is an outbound adapter only account uses (app wires
	// it); it knows no arto package.
	googleUsers := []string{"internal/account", "internal/app", "internal/google"}
	for rel, p := range pkgs {
		if !slices.Contains(googleUsers, rel) && slices.Contains(p.Imports, internal("internal/google")) {
			t.Errorf("%s imports internal/google; only account and app may", rel)
		}
	}
	for _, imp := range pkgs["internal/google"].Imports {
		if strings.HasPrefix(imp, module+"/") {
			t.Errorf("internal/google imports %s; it must know no arto package", imp)
		}
	}
	// Likewise the Web Push client: app alone wires it into notify.
	for rel, p := range pkgs {
		if rel != "internal/app" && rel != "internal/webpush" && slices.Contains(p.Imports, internal("internal/webpush")) {
			t.Errorf("%s imports internal/webpush; only app may", rel)
		}
	}
	for _, imp := range pkgs["internal/webpush"].Imports {
		if strings.HasPrefix(imp, module+"/") {
			t.Errorf("internal/webpush imports %s; it must know no arto package", imp)
		}
	}

	// The dev seed drives domain and application services, never the HTTP
	// stack: it links no adapter or composition root.
	forbid("cmd/devseed", adapters...)

	// The design catalog renders ui's partials with sample data: it links ui
	// and nothing with data, identity or another adapter.
	forbid("cmd/devui", append([]string{internal("internal/store"), internal("internal/posts"), internal("internal/media"),
		internal("internal/identity"), "database/sql"}, adapters...)...)

	// Protocol SDKs stay in their adapters: browser adapters and shared authn
	// never link the MCP SDK or Fosite, even transitively.
	fosite := "github.com/ory/fosite"
	for _, rel := range []string{"internal/web", "internal/admin", "internal/account", "internal/authn", "internal/ui"} {
		forbid(rel, mcpSDK, fosite)
	}
	forbid("internal/mcpserver", fosite)

	// Admin is part of the one web binary: the app mounts it, and nothing
	// but the composition root links it.
	if !slices.Contains(pkgs["cmd/arto"].Deps, internal("internal/admin")) {
		t.Error("cmd/arto does not link internal/admin")
	}
	for rel, p := range pkgs {
		if rel != "internal/app" && rel != "internal/admin" && slices.Contains(p.Imports, internal("internal/admin")) {
			t.Errorf("%s imports internal/admin; only app may", rel)
		}
	}
	// No second binary or composition root comes back.
	for _, rel := range []string{"cmd/console", "internal/console", "internal/consoleapp"} {
		if _, ok := pkgs[rel]; ok {
			t.Errorf("package %s exists; the admin console is part of the web app", rel)
		}
	}
	sdkOwners := map[string][]string{
		mcpSDK: {"internal/mcpserver", "internal/oauthserver"},
		fosite: {"internal/oauthserver"},
		// Only store and the domain owners of tables touch SQL; storetest
		// creates and drops the per-test databases.
		"database/sql": {"internal/store", "internal/store/storetest", "internal/jobs", "internal/posts", "internal/media", "internal/identity", "internal/notify"},
	}
	for rel, p := range pkgs {
		for _, imp := range p.Imports {
			for sdk, owners := range sdkOwners {
				if (imp == sdk || strings.HasPrefix(imp, sdk+"/")) && !slices.Contains(owners, rel) {
					t.Errorf("%s imports %s; only %v may", rel, imp, owners)
				}
			}
		}
	}

	// Domain packages import only the internal packages listed here, so one
	// domain never reaches into another's operations.
	domainImports := map[string][]string{
		"internal/config":        {"internal/identity"},
		"internal/markdown":      {"internal/chart", "internal/diagram", "internal/postcomponent", "internal/svgimage"},
		"internal/postcomponent": {"internal/chart", "internal/svgimage"},
		"internal/chart":         {},
		"internal/design":        {},
		"internal/svgimage":      {},
		"internal/artifactimage": {"internal/svgimage"},
		"internal/diagram":       {},
		"internal/ogimage":       {},
		"internal/appicon":       {},
		"internal/linkpreview":   {"internal/identity", "internal/ogimage", "internal/posts"},
		"internal/textdiff":      {},
		"internal/blob":          {},
		"internal/posts":         {"internal/artifactimage", "internal/blob", "internal/design", "internal/jobs", "internal/markdown", "internal/store"},
		"internal/media":         {"internal/blob", "internal/jobs", "internal/store", "internal/svgimage"},
		"internal/identity":      {"internal/store"},
		"internal/notify":        {"internal/jobs", "internal/store"},
	}
	for rel, allowed := range domainImports {
		for _, imp := range pkgs[rel].Imports {
			dep, ok := strings.CutPrefix(imp, module+"/")
			if ok && !slices.Contains(allowed, dep) {
				t.Errorf("domain %s imports %s; allowed: %v", rel, dep, allowed)
			}
		}
	}
	for rel, role := range roles {
		if role == "domain" {
			if _, ok := domainImports[rel]; !ok {
				t.Errorf("domain package %s has no domainImports entry", rel)
			}
		}
	}
}

const sqliteCheckFix = "engine differences go behind a consumer-side capability interface " +
	"(posts.SearchIndex, internal/blob, jobs, store.WriteTx) implemented in an engine-adapter file " +
	"(*_sqlite.go, *_postgres.go) and chosen in internal/backends; product gating follows mode wiring " +
	"(posts.Options.PublicReads, web.RegisterLocal), never the engine"

// TestIsSQLiteConfined keeps engine checks in store and engine-adapter files
// so domain and adapter code never mistake the engine for the product mode.
func TestIsSQLiteConfined(t *testing.T) {
	root := "../.."
	counts := map[string]int{}
	for _, dir := range []string{"cmd", "internal", "e2e"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !strings.HasSuffix(rel, ".go") || strings.HasPrefix(rel, "internal/store/") || engineAdapterFile(rel) {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "IsSQLite" {
					counts[rel]++
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	for rel, n := range counts {
		t.Errorf("%s references IsSQLite %d times: %s", rel, n, sqliteCheckFix)
	}
}

// engineAdapterFile reports whether rel holds one engine's implementation.
func engineAdapterFile(rel string) bool {
	base := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(rel), ".go"), "_test")
	return strings.HasSuffix(base, "_sqlite") || strings.HasSuffix(base, "_postgres")
}

// engineConstructors open or build one engine's or files backend's
// implementation. Only internal/backends selects them from configuration;
// the listed packages are exempt for the reason given.
var engineConstructors = map[string]map[string][]string{
	"store": {
		// storetest opens the per-test databases; localinstall migrates the
		// installed SQLite file before restarting the service.
		"Open":       {"internal/store/storetest"},
		"OpenSQLite": {"internal/store/storetest", "internal/localinstall"},
	},
	"jobs":  {"NewPostgres": nil, "NewSQLite": nil},
	"blob":  {"OpenFilesystem": nil, "OpenS3": nil, "OpenMemory": nil},
	"posts": {"NewPostgresIndex": nil, "NewSQLiteIndex": nil},
}

// TestBackendsSelectImplementations keeps engine and files backend
// selection in internal/backends (ADR 0029): production code elsewhere
// never calls an engine or blob driver constructor. Tests may, to build one
// engine's fixtures.
func TestBackendsSelectImplementations(t *testing.T) {
	const fix = "open storage with backends.Open (testkit for tests)"
	root := "../.."
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if rel == "internal/backends" {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				x, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				if exempt, ok := engineConstructors[x.Name][sel.Sel.Name]; ok && !slices.Contains(exempt, rel) {
					t.Errorf("%s calls %s.%s; %s", filepath.ToSlash(path[len(root)+1:]), x.Name, sel.Sel.Name, fix)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}

// TestSQLTxOnlyInJobs keeps the raw transaction under store.WriteTx for
// River's transactional enqueue: anything else committing, rolling back or
// writing through it would bypass WriteTx's AfterCommit hooks.
func TestSQLTxOnlyInJobs(t *testing.T) {
	root := "../.."
	for _, dir := range []string{"cmd", "internal", "e2e"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !strings.HasSuffix(rel, ".go") || strings.HasPrefix(rel, "internal/jobs/") || strings.HasPrefix(rel, "internal/store/") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "SQLTx" {
					if x, ok := sel.X.(*ast.Ident); ok && x.Name == "store" {
						t.Errorf("%s calls store.SQLTx; only internal/jobs may (enqueue through jobs.Queue.EnqueueTx)", rel)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}
