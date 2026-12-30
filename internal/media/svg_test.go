package media_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flexdinesh/arto/internal/media"
)

const movingSVG = `<svg viewBox="0 0 120 60"><circle cx="20" cy="30" r="8"><animate attributeName="cx" values="20;100;20" dur="2s" repeatCount="indefinite"/></circle></svg>`

func TestSVGHTTPMotionVariants(t *testing.T) {
	t.Parallel()
	eachFixture(t, 0, checkSVGHTTPMotionVariants)
}

func checkSVGHTTPMotionVariants(t *testing.T, f fixture) {
	img, _ := f.upload(t, f.alice, []byte(movingSVG), "Moving dot")
	mux := http.NewServeMux()
	media.NewHTTP(f.svc, nil).Register(mux)
	get := func(path, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	animated := get(img.Path(), "")
	static := get(img.Path()+"?motion=reduce", "")
	if animated.Code != 200 || static.Code != 200 {
		t.Fatalf("SVG responses: %d/%d", animated.Code, static.Code)
	}
	if !bytes.Contains(animated.Body.Bytes(), []byte(`<animate `)) || bytes.Contains(static.Body.Bytes(), []byte(`<animate`)) || !bytes.Contains(static.Body.Bytes(), []byte(`cx="20"`)) {
		t.Fatal("incorrect motion variants")
	}
	if static.Header().Get("ETag") == animated.Header().Get("ETag") {
		t.Fatal("motion variants share ETag")
	}
	for _, w := range []*httptest.ResponseRecorder{animated, static} {
		if w.Header().Get("Content-Type") != "image/svg+xml" || w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("unsafe SVG headers: %v", w.Header())
		}
	}
	if w := get(img.Path()+"?motion=reduce", static.Header().Get("ETag")); w.Code != http.StatusNotModified {
		t.Errorf("static conditional GET = %d", w.Code)
	}
	if w := get(img.Path()+"?motion=reduce", animated.Header().Get("ETag")); w.Code != http.StatusOK {
		t.Errorf("cross-variant conditional GET = %d", w.Code)
	}
	if err := f.svc.Delete(context.Background(), f.alice, img.ID); err != nil {
		t.Fatal(err)
	}
	if w := get(img.Path()+"?motion=reduce", ""); w.Code != http.StatusNotFound {
		t.Errorf("deleted static GET = %d", w.Code)
	}
}

func TestSVGUploadRejectsUnsafeSource(t *testing.T) {
	t.Parallel()
	eachFixture(t, 0, checkSVGUploadRejectsUnsafeSource)
}

func checkSVGUploadRejectsUnsafeSource(t *testing.T, f fixture) {
	for _, body := range []string{`<script>alert(1)</script>`, `<circle onload="alert(1)"/>`, `<use href="https://example.com/x"/>`, `<circle><animate attributeName="href" to="javascript:alert(1)" dur="1s"/></circle>`} {
		_, _, err := f.svc.Upload(context.Background(), f.alice, media.UploadInput{Data: []byte(`<svg width="1" height="1">` + body + `</svg>`), Alt: "Image"})
		wantInvalid(t, "unsafe SVG", err, "data")
	}
	if f.count(t, "images") != 0 {
		t.Fatal("rejected SVG persisted")
	}
}
