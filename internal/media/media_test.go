package media_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

// 1x1 lossless WebP.
var webpData = []byte("RIFF\x1a\x00\x00\x00WEBPVP8L\x0d\x00\x00\x00\x2f\x00\x00\x00\x10\x07\x10\x11\x11\x88\x88\xfe\x07\x00")

func testImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	return img
}

func encode(t *testing.T, kind string, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	var err error
	switch kind {
	case "png":
		err = png.Encode(&buf, testImage(w, h))
	case "jpg":
		err = jpeg.Encode(&buf, testImage(w, h), nil)
	case "gif":
		err = gif.Encode(&buf, testImage(w, h), nil)
	case "webp":
		return webpData
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type fixture struct {
	env   *testkit.Env
	svc   *media.Service
	db    *store.DB
	clock *testkit.Clock
	alice media.Owner
	bob   media.Owner
}

// newFixture returns env's media service and two owners created the way
// env's mode does, each acting in the installation team.
func newFixture(t *testing.T, env *testkit.Env) fixture {
	t.Helper()
	alice := env.Owner(t, "alice", "Alice")
	bob := env.Owner(t, "bob", "Bob")
	return fixture{env: env, svc: env.Media, db: env.DB, clock: env.Clock, alice: env.MediaOwner(alice.ID), bob: env.MediaOwner(bob.ID)}
}

// eachFixture runs check on a local SQLite fixture (testkit.EachWith), with
// the given image size limit (0: the default).
func eachFixture(t *testing.T, maxBytes int64, check func(*testing.T, fixture)) {
	t.Helper()
	testkit.EachWith(t, testkit.Options{MaxImageBytes: maxBytes}, func(t *testing.T, env *testkit.Env) {
		check(t, newFixture(t, env))
	})
}

// open reads an image owner owns through Open.
func (f fixture) open(t *testing.T, owner media.Owner, id string) (media.Image, []byte, error) {
	t.Helper()
	img, content, err := f.svc.Open(context.Background(), owner, id)
	if err != nil {
		return img, nil, err
	}
	return img, readAll(t, content), nil
}

// readAll reads and closes image content.
func readAll(t *testing.T, content io.ReadCloser) []byte {
	t.Helper()
	defer content.Close()
	b, err := io.ReadAll(content)
	if err != nil {
		t.Fatalf("read content: %v", err)
	}
	return b
}

func (f fixture) upload(t *testing.T, owner media.Owner, data []byte, alt string) (media.Image, bool) {
	t.Helper()
	img, already, err := f.svc.Upload(context.Background(), owner, media.UploadInput{Data: data, Alt: alt})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	return img, already
}

func wantInvalid(t *testing.T, name string, err error, field string) {
	t.Helper()
	ve, ok := errors.AsType[*media.ValidationError](err)
	if !ok || ve.Field != field {
		t.Errorf("%s: err = %v, want a ValidationError on %s", name, err, field)
	}
}

func (f fixture) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := f.db.Read.QueryRowContext(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func ids(imgs []media.Image) []string {
	out := make([]string, len(imgs))
	for i, img := range imgs {
		out[i] = img.ID
	}
	return out
}

func TestMediaStorage(t *testing.T) {
	t.Parallel()
	checks := []struct {
		name     string
		maxBytes int64
		run      func(*testing.T, fixture)
		// engines runs the check on Postgres too: an invariant under
		// concurrent writers (ADR 0032).
		engines bool
	}{
		{"upload_formats", 0, testUploadFormats, false},
		{"upload_rejects", 1024, testUploadRejects, false},
		{"dedupe_per_owner", 0, testUploadDedupePerOwner, false},
		{"cross_owner_not_found", 0, testCrossOwnerNotFound, false},
		{"delete_shared_image", 0, testDeleteSharedImage, false},
		{"open_public", 0, testOpenPublic, false},
		{"instance_stats", 0, testInstanceStats, false},
		{"stores_blob", 0, testStoresBlob, false},
		{"delete_reupload_new_key", 0, testDeleteReuploadNewKey, false},
		{"crash_leaves_swept_orphan", 0, testCrashLeavesSweptOrphan, false},
		{"concurrent_uploads_one_blob", 0, testConcurrentUploadsOneBlob, true},
		// Both engines: window functions over the library's order.
		{"entry_neighbours", 0, testEntryNeighbours, true},
		{"filename", 0, testFilename, false},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			t.Parallel()
			o := testkit.Options{MaxImageBytes: check.maxBytes}
			each := testkit.EachWith
			if check.engines {
				each = testkit.EachEngineWith
			}
			each(t, o, func(t *testing.T, env *testkit.Env) { check.run(t, newFixture(t, env)) })
		})
	}
}

// testEntryNeighbours: an entry's position and neighbours follow List, within
// its owner's library only.
func testEntryNeighbours(t *testing.T, f fixture) {
	ctx := context.Background()
	for w := 1; w <= 4; w++ {
		o := f.alice
		if w == 2 {
			o = f.bob
		}
		// The last two share a time, so the id breaks the tie.
		if w < 4 {
			f.clock.Advance(time.Minute)
		}
		if _, _, err := f.svc.Upload(ctx, o, media.UploadInput{Data: encode(t, "png", w, 1), Alt: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	list, _, err := f.svc.List(ctx, f.alice, 0, 0)
	if err != nil || len(list) != 3 {
		t.Fatalf("list = %v, %v", ids(list), err)
	}
	for i, img := range list {
		want := media.Entry{Image: img, Position: i + 1, Total: 3}
		if i > 0 {
			want.Newer = list[i-1].ID
		}
		if i < 2 {
			want.Older = list[i+1].ID
		}
		if got, err := f.svc.Entry(ctx, f.alice, img.ID); err != nil || got != want {
			t.Errorf("entry %d = %+v, %v; want %+v", i, got, err, want)
		}
	}
}

// testFilename: an upload keeps the file's basename, a re-upload names an
// unnamed image once, and an unsafe name never fails the upload.
func testFilename(t *testing.T, f fixture) {
	ctx := context.Background()
	in := media.UploadInput{Data: encode(t, "png", 3, 3), Alt: "x", Filename: "bad\nname.png"}
	for _, step := range []struct{ name, want string }{
		{"bad\nname.png", ""}, {"/tmp/first.png", "first.png"}, {"second.png", "first.png"},
	} {
		in.Filename = step.name
		if img, _, err := f.svc.Upload(ctx, f.alice, in); err != nil || img.Filename != step.want {
			t.Errorf("upload %q: filename %q, %v; want %q", step.name, img.Filename, err, step.want)
		}
	}
}

func testUploadFormats(t *testing.T, f fixture) {
	ctx := context.Background()
	f.clock.Advance(123456 * time.Microsecond)
	cases := []struct {
		kind, contentType string
		w, h              int
	}{
		{"png", "image/png", 3, 2},
		{"jpg", "image/jpeg", 4, 5},
		{"gif", "image/gif", 6, 7},
		{"webp", "image/webp", 1, 1},
	}
	for _, tc := range cases {
		data := encode(t, tc.kind, tc.w, tc.h)
		img, already, err := f.svc.Upload(ctx, f.alice, media.UploadInput{Data: data, Alt: "  a   cat "})
		if err != nil {
			t.Fatalf("%s: %v", tc.kind, err)
		}
		if already || img.ContentType != tc.contentType || img.Ext != tc.kind ||
			img.Width != tc.w || img.Height != tc.h || img.Size != int64(len(data)) || img.Alt != "a cat" ||
			!img.CreatedAt.Equal(f.clock.Now()) {
			t.Errorf("%s: %+v already=%v", tc.kind, img, already)
		}
		if len(img.ID) != 24 || img.Path() != "/media/"+img.ID+"."+tc.kind {
			t.Errorf("%s: id=%q path=%q", tc.kind, img.ID, img.Path())
		}
		got, raw, err := f.open(t, f.alice, img.ID)
		if err != nil || !bytes.Equal(raw, data) || got != img {
			t.Errorf("%s: open = %+v %v", tc.kind, got, err)
		}
		if got, err := f.svc.Get(ctx, f.alice, img.ID); err != nil || got != img {
			t.Errorf("%s: get = %+v %v", tc.kind, got, err)
		}
	}
	list, total, err := f.svc.List(ctx, f.alice, 0, 2)
	if err != nil || total != 4 || len(list) != 2 {
		t.Errorf("list = %d/%d %v", len(list), total, err)
	}
}

func testUploadRejects(t *testing.T, f fixture) {
	ctx := context.Background()
	cases := map[string][]byte{
		"empty":     nil,
		"svg":       []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"text":      []byte("hello world"),
		"html":      []byte("<!doctype html><p>x"),
		"truncated": encode(t, "png", 2, 2)[:20],
		"fake webp": []byte("RIFF\x00\x00\x00\x00WEBPgarbage"),
		"oversize":  append(encode(t, "png", 1, 1), make([]byte, 2048)...),
	}
	for name, data := range cases {
		_, _, err := f.svc.Upload(ctx, f.alice, media.UploadInput{Data: data, Alt: "an image"})
		wantInvalid(t, name, err, "data")
	}
	for name, alt := range map[string]string{"long alt": strings.Repeat("a", 301), "no alt": " \n "} {
		_, _, err := f.svc.Upload(ctx, f.alice, media.UploadInput{Data: encode(t, "png", 1, 1), Alt: alt})
		wantInvalid(t, name, err, "alt")
	}
	if n := f.count(t, "images"); n != 0 {
		t.Errorf("stored %d rejected images", n)
	}
}

func testUploadDedupePerOwner(t *testing.T, f fixture) {
	data := encode(t, "png", 2, 2)

	first, already := f.upload(t, f.alice, data, "alice's private note")
	if already {
		t.Fatal("first upload reported already owned")
	}
	f.clock.Advance(time.Minute)
	again, already := f.upload(t, f.alice, data, "second")
	if !already || again != first {
		t.Fatalf("re-upload = %+v already=%v, want %+v already=true", again, already, first)
	}

	bobs, already := f.upload(t, f.bob, data, "bob's alt")
	if already {
		t.Fatal("bob's first upload reported already owned")
	}
	if bobs.ID != first.ID || bobs.Alt != "bob's alt" || !bobs.CreatedAt.Equal(f.clock.Now()) {
		t.Fatalf("bob's image = %+v; want same id, his own alt and time", bobs)
	}
	if _, already := f.upload(t, f.bob, data, "an image"); !already {
		t.Fatal("bob's re-upload not reported as already owned")
	}
	if got, err := f.svc.Get(context.Background(), f.alice, first.ID); err != nil || got != first {
		t.Fatalf("alice's image after bob upload = %+v, %v", got, err)
	}
	if n := f.count(t, "images"); n != 1 {
		t.Errorf("images = %d, want 1 shared blob", n)
	}
	if n := f.count(t, "image_owners"); n != 2 {
		t.Errorf("image_owners = %d, want 2", n)
	}
}

func testCrossOwnerNotFound(t *testing.T, f fixture) {
	ctx := context.Background()
	img, _ := f.upload(t, f.alice, encode(t, "png", 2, 2), "an image")

	if _, err := f.svc.Get(ctx, f.bob, img.ID); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("Get: %v", err)
	}
	if _, _, err := f.svc.Open(ctx, f.bob, img.ID); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("Open: %v", err)
	}
	if list, total, err := f.svc.List(ctx, f.bob, 0, 0); err != nil || total != 0 || len(list) != 0 {
		t.Errorf("List = %v/%d %v", ids(list), total, err)
	}
	if err := f.svc.Delete(ctx, f.bob, img.ID); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("Delete: %v", err)
	}
	if _, err := f.svc.Get(ctx, f.alice, img.ID); err != nil {
		t.Errorf("alice lost her image: %v", err)
	}
}

func testDeleteSharedImage(t *testing.T, f fixture) {
	ctx := context.Background()
	data := encode(t, "png", 2, 2)
	img, _ := f.upload(t, f.alice, data, "an image")
	f.upload(t, f.bob, data, "an image")

	if err := f.svc.Delete(ctx, f.alice, img.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Get(ctx, f.alice, img.ID); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("alice get after delete: %v", err)
	}
	if _, raw, err := f.open(t, f.bob, img.ID); err != nil || !bytes.Equal(raw, data) {
		t.Fatalf("bob open after alice delete: %v", err)
	}
	if n := f.count(t, "images"); n != 1 {
		t.Errorf("images = %d, want blob kept for bob", n)
	}

	if err := f.svc.Delete(ctx, f.bob, img.ID); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, "images"); n != 0 {
		t.Errorf("images = %d, want blob removed with last owner", n)
	}
	if err := f.svc.Delete(ctx, f.bob, img.ID); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	// Re-uploading after full removal stores it afresh.
	if _, already := f.upload(t, f.alice, data, "an image"); already {
		t.Error("re-upload after delete reported already owned")
	}
}

func TestHTTP(t *testing.T) {
	t.Parallel()
	t.Run("public", func(t *testing.T) {
		t.Parallel()
		eachFixture(t, 0, func(t *testing.T, f fixture) {
			testHTTP(t, f, func(mux *http.ServeMux) { media.NewHTTP(f.svc, nil).Register(mux) },
				"public, max-age=31536000, immutable", true)
		})
	})
	t.Run("local", func(t *testing.T) {
		t.Parallel()
		eachFixture(t, 0, func(t *testing.T, f fixture) {
			testHTTP(t, f, func(mux *http.ServeMux) { media.NewHTTP(f.svc, nil).RegisterLocal(mux, f.alice) },
				"private, no-store", false)
		})
	})
}

// testHTTP serves alice's image through register and checks every header,
// conditional and range requests, and 404s. With others, another owner's
// image is served too (public serving); with RegisterLocal it is not.
func testHTTP(t *testing.T, f fixture, register func(*http.ServeMux), cache string, others bool) {
	data := encode(t, "png", 2, 2)
	img, _ := f.upload(t, f.alice, data, "an image")
	bobs, _ := f.upload(t, f.bob, encode(t, "png", 3, 2), "bob's image")
	mux := http.NewServeMux()
	register(mux)

	do := func(method, path string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Anyone with the URL gets the image, signed in or not.
	rec := do(http.MethodGet, img.Path(), nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
		t.Fatalf("anonymous GET = %d (%d bytes)", rec.Code, rec.Body.Len())
	}
	want := map[string]string{
		"Content-Type":            "image/png",
		"ETag":                    `"` + img.ID + `"`,
		"Cache-Control":           cache,
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}

	rec = do(http.MethodGet, img.Path(), map[string]string{"If-None-Match": `"` + img.ID + `"`})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("conditional GET = %d", rec.Code)
	}
	rec = do(http.MethodGet, img.Path(), map[string]string{"Range": "bytes=1-4"})
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), data[1:5]) {
		t.Errorf("range GET = %d %q, want 206 %q", rec.Code, rec.Body.Bytes(), data[1:5])
	}
	rec = do(http.MethodHead, img.Path(), nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != strconv.Itoa(len(data)) {
		t.Errorf("HEAD = %d, %d body bytes, length %q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}

	wantBob := http.StatusNotFound
	if others {
		wantBob = http.StatusOK
	}
	if rec := do(http.MethodGet, bobs.Path(), nil); rec.Code != wantBob {
		t.Errorf("other owner's image = %d, want %d", rec.Code, wantBob)
	}

	for _, path := range []string{
		"/media/" + img.ID + ".jpg",
		"/media/" + img.ID,
		"/media/" + img.ID + ".svg",
		"/media/000000000000000000000000.png",
		"/media/ZZZ.png",
	} {
		if rec := do(http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, rec.Code)
		}
	}

	// Once its last owner deletes it, the image is gone for everyone.
	if err := f.svc.Delete(context.Background(), f.alice, img.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if rec := do(http.MethodGet, img.Path(), nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleted GET = %d, want 404", rec.Code)
	}
}

func testOpenPublic(t *testing.T, f fixture) {
	ctx := context.Background()
	data := encode(t, "png", 3, 3)
	f.clock.Advance(123456 * time.Microsecond)
	img, _ := f.upload(t, f.alice, data, "alice's alt")
	f.clock.Advance(time.Second)
	f.upload(t, f.bob, data, "bob's alt")

	got, content, err := f.svc.OpenPublic(ctx, img.ID)
	if err != nil {
		t.Fatalf("OpenPublic: %v", err)
	}
	b := readAll(t, content)
	if got.ID != img.ID || got.Ext != "png" || !got.CreatedAt.Equal(img.CreatedAt) || !bytes.Equal(b, data) {
		t.Errorf("OpenPublic = %+v (%d bytes)", got, len(b))
	}
	if got.Alt != "" {
		t.Errorf("OpenPublic leaked an owner's alt %q", got.Alt)
	}
	if _, _, err := f.svc.OpenPublic(ctx, "000000000000000000000000"); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("missing image = %v, want ErrNotFound", err)
	}

	// The blob stays while any owner keeps it.
	if err := f.svc.Delete(ctx, f.alice, img.ID); err != nil {
		t.Fatalf("Delete alice: %v", err)
	}
	if _, content, err := f.svc.OpenPublic(ctx, img.ID); err != nil {
		t.Errorf("OpenPublic with bob still owning = %v", err)
	} else {
		readAll(t, content)
	}
	if err := f.svc.Delete(ctx, f.bob, img.ID); err != nil {
		t.Fatalf("Delete bob: %v", err)
	}
	if _, _, err := f.svc.OpenPublic(ctx, img.ID); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("OpenPublic after last owner deleted = %v, want ErrNotFound", err)
	}
}

// Disabling an owner hides their public posts (posts.GetPublic) but not their
// images: URLs already shared keep working, by product decision.
func TestOpenPublicIgnoresDisabledOwner(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		ctx := context.Background()
		admin := env.Admin(t, "alice@example.com", "Alice")
		member := env.Member(t, admin, "bob@example.com", "Bob")
		img := env.Image(t, env.MediaOwner(member.ID), 3, 3, "bob's alt")
		if err := env.Identity.SetDisabled(ctx, admin.ID, member.ID, true); err != nil {
			t.Fatalf("SetDisabled: %v", err)
		}
		if _, content, err := env.Media.OpenPublic(ctx, img.ID); err != nil {
			t.Errorf("OpenPublic of a disabled owner's image = %v, want served", err)
		} else {
			readAll(t, content)
		}
	})
}

// The media library is keyed by user and team: another team's member, the
// same user acting in another team, and a non-member see nothing; empty
// owner fields are validation errors.
func TestMediaScoping(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, env *testkit.Env) {
		ctx := context.Background()
		admin := env.Admin(t, "admin@example.com", "Admin")
		alice := env.Member(t, admin, "alice@example.com", "Alice")
		dan := env.Member(t, admin, "dan@example.com", "Dan")
		crew := env.SharedTeam(t, admin, "Crew", alice, dan)
		// The instance admin who created Crew is not a member of it.
		nonMember := media.Owner{TeamID: crew.ID, UserID: admin.ID}

		owner := env.MediaOwner(alice.ID)
		data := testkit.PNG(t, 4, 3)
		img, _, err := env.Media.Upload(ctx, owner, media.UploadInput{Data: data, Alt: "alice's"})
		if err != nil {
			t.Fatalf("Upload: %v", err)
		}

		outsiders := map[string]media.Owner{
			"other team's member":   {TeamID: crew.ID, UserID: dan.ID},
			"same user, other team": {TeamID: crew.ID, UserID: alice.ID},
			"non-member":            nonMember,
		}
		for name, o := range outsiders {
			if _, err := env.Media.Get(ctx, o, img.ID); !errors.Is(err, media.ErrNotFound) {
				t.Errorf("%s: Get = %v, want ErrNotFound", name, err)
			}
			if _, err := env.Media.Entry(ctx, o, img.ID); !errors.Is(err, media.ErrNotFound) {
				t.Errorf("%s: Entry = %v, want ErrNotFound", name, err)
			}
			if _, _, err := env.Media.Open(ctx, o, img.ID); !errors.Is(err, media.ErrNotFound) {
				t.Errorf("%s: Open = %v, want ErrNotFound", name, err)
			}
			if list, total, err := env.Media.List(ctx, o, 0, 0); err != nil || total != 0 || len(list) != 0 {
				t.Errorf("%s: List = %v/%d %v, want empty", name, ids(list), total, err)
			}
			if err := env.Media.Delete(ctx, o, img.ID); !errors.Is(err, media.ErrNotFound) {
				t.Errorf("%s: Delete = %v, want ErrNotFound", name, err)
			}
		}

		// A non-member uploads nothing.
		if _, _, err := env.Media.Upload(ctx, nonMember,
			media.UploadInput{Data: testkit.PNG(t, 5, 5), Alt: "dan's"}); !errors.Is(err, media.ErrNotFound) {
			t.Errorf("non-member Upload = %v, want ErrNotFound", err)
		}

		// The same bytes in Alice's other team are a new library entry.
		inCrew := media.Owner{TeamID: crew.ID, UserID: alice.ID}
		again, already, err := env.Media.Upload(ctx, inCrew, media.UploadInput{Data: data, Alt: "crew's"})
		if err != nil || already || again.ID != img.ID || again.Alt != "crew's" {
			t.Fatalf("Upload in Crew = %+v already=%v %v, want a new entry for the same image", again, already, err)
		}
		if got, err := env.Media.Get(ctx, owner, img.ID); err != nil || got.Alt != "alice's" {
			t.Errorf("Get in the installation team = %+v %v, want the original entry", got, err)
		}
		var keys int
		for _, err := range env.Blobs.List(ctx, media.KeyPrefix) {
			if err != nil {
				t.Fatalf("list blobs: %v", err)
			}
			keys++
		}
		if keys != 1 {
			t.Errorf("blobs = %d, want 1 (shared bytes, nothing from the non-member)", keys)
		}

		png := media.UploadInput{Data: testkit.PNG(t, 2, 1), Alt: "an image"}
		for field, o := range map[string]media.Owner{"user": {TeamID: env.Team()}, "team": {UserID: alice.ID}} {
			_, _, err := env.Media.Upload(ctx, o, png)
			wantInvalid(t, "Upload", err, field)
			_, err = env.Media.Get(ctx, o, img.ID)
			wantInvalid(t, "Get", err, field)
			_, err = env.Media.Entry(ctx, o, img.ID)
			wantInvalid(t, "Entry", err, field)
			_, _, err = env.Media.Open(ctx, o, img.ID)
			wantInvalid(t, "Open", err, field)
			_, _, err = env.Media.List(ctx, o, 0, 0)
			wantInvalid(t, "List", err, field)
			wantInvalid(t, "Delete", env.Media.Delete(ctx, o, img.ID), field)
		}
	})
}
