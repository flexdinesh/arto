package web_test

import (
	"encoding/json"
	"html"
	"mime"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func createTXT(t testing.TB, f fixture, a posts.Actor, visibility posts.Visibility, status posts.Status, source string) posts.FileCommit {
	t.Helper()
	name := "résumé notes.txt"
	p, err := f.svc.CreateArtifactFile(t.Context(), posts.CreateInput{
		Actor: a, Persona: "claude-ops", Format: posts.FormatTXT, Visibility: visibility, Status: status,
	}, posts.FileSource{Name: name, Text: &source}, posts.ValidateTXT)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func fileRoute(id string, version int, history bool, action string) string {
	base := "/_/files/" + id + "/"
	if history {
		base += "revisions/"
	}
	return base + strconv.Itoa(version) + "/" + action
}

func TestTXTProtectedOriginal(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	actor := posts.Actor{UserID: f.alice.id, TeamID: f.design.ID}
	source := "\uFEFF雪\r\n<script>\t\x1b[0m\r\n"
	shared := createTXT(t, f.fixture, actor, posts.VisibilityTeam, posts.StatusPublished, source)
	private := createTXT(t, f.fixture, actor, posts.VisibilityPrivate, posts.StatusPublished, source)
	draft := createTXT(t, f.fixture, actor, posts.VisibilityLink, posts.StatusDraft, source)
	link := createTXT(t, f.fixture, actor, posts.VisibilityLink, posts.StatusPublished, source)
	empty := createTXT(t, f.fixture, actor, posts.VisibilityTeam, posts.StatusPublished, "")
	read := func(a *account, method, path, byteRange, etag string) response {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		if byteRange != "" {
			r.Header.Set("Range", byteRange)
		}
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		resp := f.do(t, a, r)
		for k, v := range map[string]string{
			"Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff",
			"Content-Security-Policy": "default-src 'none'; sandbox; frame-ancestors 'none'",
		} {
			if resp.header.Get(k) != v {
				t.Errorf("%s = %q, want %q", k, resp.header.Get(k), v)
			}
		}
		return resp
	}
	orig := fileRoute(shared.ID, shared.Version, false, "original")
	full := read(&f.bob, http.MethodGet, orig, "", "")
	full.wantStatus(t, http.StatusOK)
	disp, fields, err := mime.ParseMediaType(full.header.Get("Content-Disposition"))
	if err != nil || disp != "attachment" || fields["filename"] != "résumé notes.txt" || full.body != source ||
		full.header.Get("Content-Length") != strconv.Itoa(len(source)) {
		t.Fatalf("original response headers=%v, bytes=%q", full.header, full.body)
	}
	head := read(&f.bob, http.MethodHead, orig, "bytes=2-4", "")
	head.wantStatus(t, http.StatusPartialContent)
	if head.body != "" || head.header.Get("Content-Length") != "3" {
		t.Fatalf("HEAD returned %q, %v", head.body, head.header)
	}
	r := read(&f.bob, http.MethodGet, orig, "bytes=2-4", "")
	r.wantStatus(t, http.StatusPartialContent)
	if r.body != source[2:5] || r.header.Get("Content-Range") != "bytes 2-4/"+strconv.Itoa(len(source)) {
		t.Fatalf("range returned %q, %v", r.body, r.header)
	}
	for _, invalid := range []string{"bytes=999-", "bytes=0-1,3-4", "bytes=-0", "bytes=wrong"} {
		r := read(&f.bob, http.MethodGet, orig, invalid, "")
		r.wantStatus(t, http.StatusRequestedRangeNotSatisfiable)
		if r.header.Get("Content-Range") != "bytes */"+strconv.Itoa(len(source)) {
			t.Fatalf("invalid range metadata: %v", r.header)
		}
	}
	zero := fileRoute(empty.ID, 1, false, "original")
	read(&f.bob, http.MethodGet, zero, "bytes=0-", "").wantStatus(t, http.StatusRequestedRangeNotSatisfiable)
	if r := read(&f.bob, http.MethodGet, zero, "", ""); r.status != http.StatusOK || r.body != "" || r.header.Get("Content-Length") != "0" {
		t.Fatalf("empty file: %+v", r)
	}
	for _, p := range []posts.FileCommit{shared, private, draft} {
		for _, viewer := range []*account{nil, &f.dave} {
			r := read(viewer, http.MethodGet, fileRoute(p.ID, 1, false, "original"), "bytes=999-", "*")
			r.wantStatus(t, http.StatusNotFound)
			if r.header.Get("Content-Range") != "" || r.header.Get("Content-Disposition") != "" || r.header.Get("ETag") != "" {
				t.Fatalf("denied response disclosed file metadata: %v", r.header)
			}
		}
	}
	for _, p := range []posts.FileCommit{private, draft} {
		read(&f.bob, http.MethodGet, fileRoute(p.ID, 1, false, "page"), "", "").wantStatus(t, http.StatusNotFound)
	}
	linkOriginal := fileRoute(link.ID, 1, false, "original")
	read(nil, http.MethodGet, linkOriginal, "bytes=0-0", "").wantStatus(t, http.StatusPartialContent)
	history := fileRoute(shared.ID, 1, true, "original")
	read(&f.bob, http.MethodGet, history, "bytes=0-0", "").wantStatus(t, http.StatusNotFound)
	read(&f.alice, http.MethodGet, history, "bytes=0-0", "").wantStatus(t, http.StatusPartialContent)

	p, err := f.svc.Get(t.Context(), actor, shared.ID)
	if err != nil {
		t.Fatal(err)
	}
	form := metadataForm(p)
	form.Set("title", "Owner title")
	f.postAs(t, &f.alice, editAPI(p), form).wantStatus(t, http.StatusOK)
	read(&f.bob, http.MethodGet, orig, "bytes=0-0", full.header.Get("ETag")).wantStatus(t, http.StatusConflict)
	v2 := fileRoute(shared.ID, 2, false, "original")
	fresh := read(&f.bob, http.MethodGet, v2, "", "")
	fresh.wantStatus(t, http.StatusOK)
	if fresh.body != source || fresh.header.Get("Content-Disposition") != full.header.Get("Content-Disposition") {
		t.Fatal("editing metadata changed the original")
	}
	if _, err := f.svc.SetVisibility(t.Context(), actor, shared.ID, posts.VisibilityPrivate, "test"); err != nil {
		t.Fatal(err)
	}
	read(&f.bob, http.MethodGet, v2, "bytes=0-0", fresh.header.Get("ETag")).wantStatus(t, http.StatusNotFound)
}

func TestTXTPagesAndHistory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.env.Actor(f.alice.id)
	source := "\uFEFF<svg>\r\n\rleft\t\x1b[0m\n" + strings.Repeat("雪", 25_000) + "\r" +
		strings.Repeat("skip\n", 5200) + "uniquelastrow"
	p := createTXT(t, f, a, posts.VisibilityLink, posts.StatusPublished, source)
	saved, err := f.svc.Get(t.Context(), a, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := postPath(saved)
	first := f.getAs(t, nil, path)
	first.wantStatus(t, http.StatusOK)
	first.wantContains(t, "&lt;svg&gt;", "Next page")
	first.wantNotContains(t, "<svg>\r", "uniquelastrow", "Preview</a>", "#ZgotmplZ")
	if n := strings.Count(first.body, "data-line="); n > 96 || len(first.body) > 64<<10 {
		t.Fatalf("first render has %d rows and %d bytes", n, len(first.body))
	}
	t.Logf("TXT first document %d bytes, %d rows", len(first.body), strings.Count(first.body, "data-line="))
	paged := f.getAs(t, nil, path+"?focus=1&file_version=1&line="+strconv.Itoa(*p.Validation.Stats.Lines))
	paged.wantStatus(t, http.StatusOK)
	paged.wantContains(t, "uniquelastrow", "Previous page")

	target := fileRoute(p.ID, 1, false, "page")
	type cursor struct {
		Line   int
		Offset int64
	}
	var page struct {
		Rows []struct {
			cursor
			Text      string
			Continued bool
		}
		Next      *cursor
		Continues bool
	}
	if err := json.Unmarshal([]byte(f.get(t, target).body), &page); err != nil || len(page.Rows) != 4 ||
		page.Rows[0].Offset != 3 || page.Rows[1].Text != "" || page.Rows[2].Text != "left\t\x1b[0m" ||
		page.Rows[3].Line != 4 || !page.Continues || page.Next == nil {
		t.Fatalf("first page row semantics: %+v, %v", page, err)
	}
	offset := strconv.FormatInt(page.Next.Offset, 10)
	fallbackURL := path + "?back=3&file_version=1&offset=" + offset + "#file-line"
	first.wantContains(t, `href="`+html.EscapeString(fallbackURL)+`"`)
	fallback := f.getAs(t, nil, strings.TrimSuffix(fallbackURL, "#file-line"))
	fallback.wantStatus(t, http.StatusOK)
	fallback.wantContains(t, `data-line="4" data-offset="`+offset+`" data-continued`, "This page starts within a line.")
	next := f.get(t, target+"?offset="+offset)
	if err := json.Unmarshal([]byte(next.body), &page); err != nil || !page.Rows[0].Continued ||
		page.Rows[0].Line != 4 || strings.Contains(page.Rows[0].Text, "\uFFFD") {
		t.Fatalf("continuation position or UTF-8 changed: %+v, %v", page.Next, err)
	}
	replacement := "new\r\nfile\r\n"
	_, err = f.svc.UpdateArtifactFile(t.Context(), posts.UpdateInput{
		Actor: a, ID: p.ID, ExpectedVersion: 1,
	}, posts.FormatTXT, &posts.FileSource{Text: &replacement}, posts.ValidateTXT)
	if err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, path+"?file_version=1&line=1").wantStatus(t, http.StatusConflict)
	f.get(t, fileRoute(p.ID, 1, true, "original")).wantContains(t, "uniquelastrow")
	f.get(t, fileRoute(p.ID, 2, true, "original")).wantNotContains(t, "uniquelastrow")
	f.get(t, "/_/api/v1/search?q=uniquelastrow").wantNotContains(t, path)
	f.get(t, "/_/api/v1/search?q=résumé").wantContains(t, path)
}
