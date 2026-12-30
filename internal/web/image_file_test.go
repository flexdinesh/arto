package web_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestImageArtifactWeb(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	a := posts.Actor{UserID: f.alice.id, TeamID: f.design.ID}
	original := testkit.PNG(t, 32, 16)
	encoded := base64.StdEncoding.EncodeToString(original)
	p, err := f.svc.CreateArtifactFile(t.Context(), posts.CreateInput{
		Actor: a, Persona: "claude-ops", Format: posts.FormatImage, Title: "Packet route",
		Status: posts.StatusPublished, Visibility: posts.VisibilityTeam, AltText: "A small transparent test image",
	}, posts.FileSource{Name: "packet.png", DataBase64: &encoded}, posts.ValidateImage)
	if err != nil {
		t.Fatal(err)
	}
	current := "/_/images/" + p.ID + "/1/"
	history := "/_/images/" + p.ID + "/revisions/1/preview"
	if p.Metadata == nil {
		t.Fatal("image commit missing metadata")
	}
	path := "/p/" + p.Metadata.Slug + "--" + p.ID
	f.getAs(t, &f.bob, "/t/design/_/api/v1/library?type=image").wantContains(t, current+"thumbnail", path)
	f.getAs(t, &f.bob, path).wantStatus(t, http.StatusOK)
	for _, variant := range []string{"preview", "thumbnail", "detail"} {
		get := f.getAs(t, &f.bob, current+variant)
		get.wantStatus(t, http.StatusOK)
		if get.header.Get("Content-Type") != "image/png" || get.header.Get("Cache-Control") != "private, no-store" ||
			get.header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(get.header.Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("unprotected %s response: %v", variant, get.header)
		}
		head := f.do(t, &f.bob, httptest.NewRequest(http.MethodHead, current+variant, nil))
		head.wantStatus(t, http.StatusOK)
		if head.body != "" || head.header.Get("Content-Length") != get.header.Get("Content-Length") {
			t.Fatalf("image HEAD mismatch: %+v", head)
		}
	}
	f.getAs(t, &f.bob, current+"animation").wantStatus(t, http.StatusNotFound)
	f.getAs(t, &f.dave, current+"preview").wantStatus(t, http.StatusNotFound)
	f.getAs(t, &f.bob, history).wantStatus(t, http.StatusNotFound)
	attachment := f.getAs(t, &f.bob, fileRoute(p.ID, 1, false, "original"))
	attachment.wantStatus(t, http.StatusOK)
	if attachment.body != string(original) || attachment.header.Get("Content-Disposition") != `attachment; filename=packet.png` ||
		attachment.header.Get("Content-Type") != "application/octet-stream" || attachment.header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unsafe or altered original: %v", attachment.header)
	}
	f.getAs(t, &f.bob, fileRoute(p.ID, 1, false, "page")).wantStatus(t, http.StatusNotFound)

	edit := "/_/api/v1/artifacts/" + p.ID + "/metadata"
	f.getAs(t, &f.bob, edit).wantStatus(t, http.StatusNotFound)
	form := url.Values{"expected_version": {"1"}, "title": {"Packet route"}, "summary": {""}, "slug": {p.Metadata.Slug},
		"cover_image_url": {""}, "canonical_url": {""}, "alt_text": {""}}
	f.postAs(t, &f.alice, edit, form).wantStatus(t, http.StatusUnprocessableEntity)
	form.Set("alt_text", "Revised accessible description")
	f.postAs(t, &f.alice, edit, form).wantStatus(t, http.StatusOK)
	f.getAs(t, &f.bob, current+"preview").wantStatus(t, http.StatusConflict)
	f.getAs(t, &f.alice, history).wantStatus(t, http.StatusOK)
	diff := "/p/" + p.ID + "/revisions/2/diff"
	f.getAs(t, &f.bob, diff).wantStatus(t, http.StatusNotFound)

	if _, err := f.env.Identity.RemoveTeamMember(t.Context(), f.alice.id, f.design.ID, f.bob.id, false); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/_/images/" + p.ID + "/2/preview", "/_/images/" + p.ID + "/2/thumbnail", fileRoute(p.ID, 2, false, "original")} {
		f.getAs(t, &f.bob, target).wantStatus(t, http.StatusNotFound)
	}
}
