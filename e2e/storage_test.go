package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/blob/s3test"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

// TestDeployedStorageCombinations runs the deployed web app on every
// storage combination: data on SQLite or Postgres, files on the filesystem
// or an S3-compatible bucket. Its logged setup URL creates the first admin,
// who signs in again with the password and, over MCP, uploads an image and
// publishes a post that full-text search finds. The image is served
// through the app and its bytes sit only in the configured files backend. A
// restart keeps the post, image, session and account and offers no setup.
// Deleting the image removes its blob in a background job. No secret is
// logged.
func TestDeployedStorageCombinations(t *testing.T) {
	t.Parallel()
	for _, data := range []string{"sqlite", "postgres"} {
		for _, files := range []string{"filesystem", "s3"} {
			t.Run(data+"/"+files, func(t *testing.T) {
				t.Parallel()
				testDeployedStorage(t, data, files)
			})
		}
	}
}

// deployedStorage is one storage combination's config, environment, secrets
// and blob listing.
type deployedStorage struct {
	TOML     string
	Env      []string
	Secrets  map[string]string
	DataDir  string          // SQLite only
	FilesDir string          // filesystem only
	Blobs    func() []string // stored blob names
}

// newDeployedStorage prepares data on SQLite or Postgres and files on the
// filesystem or S3. The environment starts empty: the process inherits
// nothing.
func newDeployedStorage(t *testing.T, data, files string) deployedStorage {
	t.Helper()
	s := deployedStorage{Env: []string{}, Secrets: map[string]string{}}
	switch data {
	case "sqlite":
		// The database directory must be owner-only; the app creates it so.
		s.DataDir = filepath.Join(t.TempDir(), "data")
		s.TOML = fmt.Sprintf("[storage.data]\nbackend = \"sqlite\"\npath = %q\n", filepath.Join(s.DataDir, "arto.db"))
	case "postgres":
		// A role that only owns the database, with a password distinct
		// enough to find in the logs.
		password := randomHex(t)
		dbURL := ownedBy(t, storetest.EmptyURL(t), "app_"+randomHex(t), password)
		s.TOML = "[storage.data]\nbackend = \"postgres\"\nurl = \"${ARTO_E2E_DATABASE_URL}\"\n"
		s.Env = append(s.Env, "ARTO_E2E_DATABASE_URL="+dbURL)
		s.Secrets["database password"] = password
	}
	switch files {
	case "filesystem":
		dir := filepath.Join(t.TempDir(), "files")
		s.FilesDir = dir
		s.TOML += fmt.Sprintf("[storage.files]\nbackend = \"filesystem\"\npath = %q\n", dir)
		s.Blobs = func() []string { return blobFiles(t, dir) }
	case "s3":
		cfg := s3test.Config(t)
		cfg.Prefix = "arto/"
		s.TOML += fmt.Sprintf("[storage.files]\nbackend = \"s3\"\nendpoint = %q\nregion = %q\nbucket = %q\nprefix = %q\n"+
			"access_key_id = \"${ARTO_E2E_S3_ACCESS_KEY_ID}\"\nsecret_access_key = \"${ARTO_E2E_S3_SECRET_ACCESS_KEY}\"\n",
			cfg.Endpoint, cfg.Region, cfg.Bucket, cfg.Prefix)
		s.Env = append(s.Env, "ARTO_E2E_S3_ACCESS_KEY_ID="+cfg.AccessKeyID, "ARTO_E2E_S3_SECRET_ACCESS_KEY="+cfg.SecretAccessKey)
		s.Secrets["S3 secret key"] = cfg.SecretAccessKey
		s.Blobs = func() []string { return s3test.Keys(t, cfg) }
	}
	return s
}

func testDeployedStorage(t *testing.T, data, files string) {
	const adminEmail, adminPassword = "admin@example.com", "correct horse battery"
	fixture := newDeployedStorage(t, data, files)
	storage, env, secrets := fixture.TOML, fixture.Env, fixture.Secrets
	dataDir, filesDir, blobs := fixture.DataDir, fixture.FilesDir, fixture.Blobs
	secrets["admin password"] = adminPassword

	web1 := startWith(t, webBinary, storage, env, `mode = "deployed"`)
	setupURL := web1.waitLog(t, regexp.MustCompile(regexp.QuoteMeta(web1.base)+`/setup\?token=[A-Za-z0-9_-]{43}`))
	setupToken := strings.TrimPrefix(setupURL, web1.base+"/setup?token=")
	if !strings.Contains(web1.logs.String(), setupLogged) {
		t.Errorf("setup URL logged without %q:\n%s", setupLogged, web1.logs.String())
	}
	anon := browser(t)
	get(t, anon, web1.base+"/setup?token=wrong").wantStatus(t, "GET /setup with a wrong token", http.StatusNotFound)

	// First admin through the logged URL: signed in and on to Admin.
	adminWeb := browser(t)
	if body := expect(t, adminWeb, setupURL, http.StatusOK); !strings.Contains(body, "Create admin account") {
		t.Error("setup page has no setup form")
	}
	post(t, adminWeb, web1.base+"/setup", url.Values{
		"email": {adminEmail}, "display_name": {"Admin"}, "password": {adminPassword}, "team_name": {"Default team"}, "token": {setupToken},
	}).wantRedirect(t, "setup", "/admin")
	requireCookie(t, adminWeb, web1.base, webCookie)
	if body := reactDocument(t, adminWeb, web1.base+"/admin"); !strings.Contains(body, "Your admin account and team are ready.") {
		t.Error("Admin does not greet the new admin")
	}
	get(t, anon, setupURL).wantStatus(t, "GET setup URL after setup", http.StatusNotFound)
	// The password signs in a fresh browser too.
	signIn(t, browser(t), web1, adminEmail, adminPassword, webCookie)

	grant := issueDeployedOAuth(t, web1, web1, adminWeb, adminEmail)
	secrets["OAuth access token"] = grant.Access
	secrets["OAuth refresh token"] = grant.Refresh

	pngBytes := testPNG(t)
	cs := connectDeployedMCP(t, web1, grant.Access)
	var uploaded struct{ ID, Path, Markdown string }
	callTool(t, cs, "upload_image", map[string]any{
		"data_base64": base64.StdEncoding.EncodeToString(pngBytes), "alt": "A red square",
	}, &uploaded)
	if uploaded.ID == "" || !strings.HasPrefix(uploaded.Path, "/media/") {
		t.Fatalf("upload_image result %+v", uploaded)
	}
	var created struct{ URL string }
	callTool(t, cs, "create_artifact", map[string]any{
		"persona": "admin", "title": "Café zebrafish", "summary": "Smoke test.", "visibility": "link",
		"body_markdown": "Running allocators in production.\n\n" + uploaded.Markdown,
	}, &created)
	var listing struct {
		Items []struct{ URL, Format string }
		Total int
	}
	callTool(t, cs, "list_artifacts", map[string]any{"format": "page", "query": "allocators"}, &listing)
	if listing.Total != 1 || len(listing.Items) != 1 || listing.Items[0].URL != created.URL || listing.Items[0].Format != "page" {
		t.Fatalf("list_artifacts page search: %+v", listing)
	}
	_ = cs.Close()
	if !strings.HasPrefix(created.URL, web1.base+"/p/") {
		t.Fatalf("create_artifact url %q", created.URL)
	}
	postPath := strings.TrimPrefix(created.URL, web1.base)

	// The bytes sit only in the configured files backend.
	if got := blobs(); len(got) != 1 {
		t.Fatalf("%s blobs after one upload = %v, want one", files, got)
	}
	switch files {
	case "s3":
		if got := blobs(); !strings.HasPrefix(got[0], "arto/media/") {
			t.Errorf("S3 object %q outside the configured prefix", got[0])
		}
		if dataDir != "" {
			if got := blobFiles(t, dataDir); len(got) != 0 {
				t.Errorf("blob files beside the database with files on S3: %v", got)
			}
		}
	}
	expectMedia(t, adminWeb, web1.base+uploaded.Path, pngBytes)
	expectMedia(t, anon, web1.base+uploaded.Path, pngBytes)

	// Stemming, accent folding and prefixes all reach the post.
	for _, q := range []string{"cafe", "zebra", "allocator", "run"} {
		if !reactLibrary(t, adminWeb, web1.base, q).contains(postPath) {
			t.Errorf("search %q misses the post", q)
		}
	}
	if reactLibrary(t, adminWeb, web1.base, "walrus").Total != 0 {
		t.Error("search for an absent word lists the post")
	}
	web1.stop(t)

	if dataDir != "" {
		if info, err := os.Stat(dataDir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("database directory = %v, %v; want owner-only 0700", info, err)
		}
	}
	if filesDir != "" {
		if info, err := os.Stat(filesDir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("files directory = %v, %v; want owner-only 0700", info, err)
		}
	}

	// A restart keeps the data and sessions and offers no setup.
	web2 := startWith(t, webBinary, storage, env, `mode = "deployed"`)
	if body := expect(t, browser(t), web2.base+postPath, http.StatusOK); !strings.Contains(body, "Café zebrafish") ||
		!strings.Contains(body, uploaded.Path) {
		t.Error("link post or its image missing after restart")
	}
	reactDocument(t, adminWeb, web2.base+"/settings")
	var profile struct{ Email string }
	readAPI(t, adminWeb, web2.base+api+"/settings", &profile)
	if profile.Email != adminEmail {
		t.Fatal("profile lost the signed-in account after restart")
	}
	admin := reactDocument(t, adminWeb, web2.base+"/admin")
	checkReactEntry(t, adminWeb, web2.base, admin)
	var overview struct{ Admins, Published, Images int }
	readAPI(t, adminWeb, web2.base+api+"/admin", &overview)
	if overview.Admins != 1 || overview.Published != 1 || overview.Images != 1 {
		t.Fatalf("admin overview after restart: %+v", overview)
	}
	reactDocument(t, adminWeb, web2.base+"/media/"+uploaded.ID+"/view")
	var viewer struct {
		Image struct{ Path string }
		Uses  []struct{ Path string }
	}
	readAPI(t, adminWeb, web2.base+api+"/media/"+uploaded.ID, &viewer)
	if viewer.Image.Path != uploaded.Path || len(viewer.Uses) != 1 || viewer.Uses[0].Path != postPath {
		t.Fatal("media deep link lost its image or referencing artifact after restart")
	}
	get(t, anon, web2.base+"/setup?token="+setupToken).wantStatus(t, "setup after restart", http.StatusNotFound)
	if !reactLibrary(t, adminWeb, web2.base, "zebra").contains(postPath) {
		t.Error("search misses the post after restart")
	}
	expectMedia(t, adminWeb, web2.base+uploaded.Path, pngBytes)

	// Deleting the image (its last owner) serves a 404 at once; a job
	// removes the blob after the commit.
	post(t, adminWeb, web2.base+"/media/"+uploaded.ID+"/delete", nil).wantRedirect(t, "delete image", "/media")
	get(t, anon, web2.base+uploaded.Path).wantStatus(t, "GET deleted image", http.StatusNotFound)
	deadline := time.Now().Add(30 * time.Second)
	for got := blobs(); len(got) != 0; got = blobs() {
		if time.Now().After(deadline) {
			t.Fatalf("%s blobs 30s after deleting the image = %v, want none", files, got)
		}
		time.Sleep(100 * time.Millisecond)
	}
	web2.stop(t)

	if logs := web2.logs.String(); strings.Contains(logs, "/setup?token=") || strings.Contains(logs, setupLogged) {
		t.Errorf("restarted app offered setup:\n%s", logs)
	}
	u, err := url.Parse(web1.base)
	if err != nil {
		t.Fatal(err)
	}
	for _, ck := range adminWeb.Jar.Cookies(u) {
		if ck.Name == webCookie && ck.Value != "" {
			secrets["session cookie"] = ck.Value
		}
	}
	for _, p := range []*process{web1, web2} {
		for what, s := range secrets {
			if strings.Contains(p.logs.String(), s) {
				t.Errorf("%s logs contain the %s", p.name, what)
			}
		}
	}
	if strings.Contains(web2.logs.String(), setupToken) {
		t.Errorf("%s logs contain the setup token", web2.name)
	}
}

// callTool calls an MCP tool and decodes its structured result into dst.
func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, dst any) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || res.IsError {
		t.Fatalf("%s: %v %+v", name, err, res)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		t.Fatalf("%s result %s: %v", name, raw, err)
	}
}

// expectMedia requires target to serve want as a sandboxed, unsniffed PNG.
func expectMedia(t *testing.T, c *http.Client, target string, want []byte) {
	t.Helper()
	resp, err := c.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, want) {
		t.Fatalf("GET %s = %d with %d bytes, want 200 with the uploaded %d", target, resp.StatusCode, len(body), len(want))
	}
	for header, value := range map[string]string{
		"Content-Type":            "image/png",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
	} {
		if got := resp.Header.Get(header); got != value {
			t.Errorf("GET %s %s = %q, want %q", target, header, got, value)
		}
	}
}

// blobFiles returns the stored blob files under dir: the filesystem store
// keeps key "media/<id>" at media/<id>, beside an "<id>.attrs" sidecar.
func blobFiles(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && filepath.Base(filepath.Dir(path)) == "media" && !strings.HasSuffix(d.Name(), ".attrs") {
			names = append(names, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// testPNG returns a small opaque PNG.
func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for x := range 4 {
		for y := range 4 {
			img.Set(x, y, color.RGBA{R: 200, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
