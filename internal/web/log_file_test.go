package web_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func saveLog(t *testing.T, f fixture, a posts.Actor, visibility posts.Visibility, status posts.Status, source string) posts.FileCommit {
	t.Helper()
	commit, err := f.svc.CreateArtifactFile(t.Context(), posts.CreateInput{
		Actor: a, Persona: "claude-ops", Format: posts.FormatLog, Visibility: visibility, Status: status,
	}, posts.FileSource{Name: "incident.snapshot.log", Text: &source}, posts.ValidateLog)
	if err != nil {
		t.Fatal(err)
	}
	return commit
}

func TestLogReaderClassificationAndBounds(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.env.Actor(f.alice.id)
	cases := []struct {
		line  string
		level byte
		label string
	}{
		{"[2026-12-18 08:00:00.123+11:00] [TrAcE] 開始\tphase", 1, "trace"},
		{`{"level":"dEbUg","nested":{"level":"FATAL"}}`, 2, "debug"},
		{` {"severity":"INFO","level":"info","message":"ERR"}`, 3, "info"},
		{"08:00:00 WARNING: backoff", 4, "warn"},
		{"Err: <img src=never>\x1b[1m\u202E", 5, "error"},
		{`{"severity":"CRITICAL"}`, 6, "fatal"},
		{"ErrorRate changed", 0, "unknown"},
		{"signal contained ERROR in prose", 0, "unknown"},
		{"\tat module.Run (main.go:20)", 0, "unknown"},
		{`{"level":"INFO","severity":"ERROR"}`, 0, "unknown"},
		{`{"level":"WARN","level":"WARN"}`, 0, "unknown"},
		{"", 0, "unknown"},
	}
	var orig strings.Builder
	orig.WriteRune('\uFEFF')
	wantCounts := make(map[string]int)
	for i, tc := range cases {
		orig.WriteString(tc.line)
		orig.WriteString([]string{"\r\n", "\n", "\r"}[i%3])
		wantCounts[tc.label]++
	}
	orig.WriteString(" \n")
	wide := "INFO " + strings.Repeat("雪", 69_000) + "\r\n"
	blank := strings.Repeat("\n", posts.LogLevelBlockLines)
	orig.WriteString(wide + blank + "ERROR EOF marker")
	source := orig.String()
	c := saveLog(t, f, a, posts.VisibilityLink, posts.StatusPublished, source)
	lines := *c.Validation.Stats.Lines
	wantCounts["unknown"] += len(blank) + 1
	wantCounts["info"]++
	wantCounts["error"]++
	for label, want := range wantCounts {
		if got := c.Validation.Stats.LevelCounts[label]; got != want {
			t.Fatalf("%s: validation counted %d, want %d", label, got, want)
		}
	}
	if lines != len(cases)+3+len(blank) || len(c.Validation.Warnings) != 1 ||
		c.Validation.Warnings[0].Code != "unknown_log_levels" || c.Validation.FindingCount != 1 {
		t.Fatalf("receipt counts or aggregate advisory: %+v", c.Validation)
	}
	p, err := f.svc.Get(t.Context(), a, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := postPath(p)
	first := f.getAs(t, nil, path+"?panel=details")
	first.wantStatus(t, http.StatusOK)
	first.wantContains(t, "Jump to end", "Jump to start", "Review logs", "&lt;img src=never&gt;", "SHA-256", "<dt>FATAL</dt><dd>1</dd>")
	first.wantNotContains(t, "<img src=never>", "\x1b", "\u202E", "EOF marker")
	first.body = html.UnescapeString(first.body)
	first.wantContains(t, "⟦U+001B⟧", "⟦U+202E⟧")
	f.getAs(t, nil, path+"?focus=1&tail=1&file_version=1").wantContains(t, "EOF marker")
	f.get(t, "/_/api/v1/search?q=incident&type=log").wantContains(t, path)
	f.get(t, "/_/api/v1/search?q=marker").wantNotContains(t, path)

	type row struct {
		Line, Level int
		Text        string
		Partial     bool
	}
	page := func(query string) []row {
		t.Helper()
		r := f.get(t, fileRoute(c.ID, 1, false, "page")+"?"+query)
		r.wantStatus(t, http.StatusOK)
		var page struct{ Rows []row }
		if err := json.Unmarshal([]byte(r.body), &page); err != nil {
			t.Fatal(err)
		}
		return page.Rows
	}
	rows := page("from=1&through=12&line=1")
	if len(rows) != len(cases) {
		t.Fatalf("first context: %+v", rows)
	}
	for i, tc := range cases {
		if got := rows[i]; got.Line != i+1 || got.Level != int(tc.level) || got.Text != tc.line {
			t.Fatalf("line %d: %+v, want %+v", i+1, got, tc)
		}
	}
	last := page(fmt.Sprintf("from=%d&through=%d&line=%d", lines-5, lines, lines-5))
	if len(last) != 6 || last[5].Line != lines || last[5].Level != 5 || last[5].Text != "ERROR EOF marker" {
		t.Fatalf("end context: %+v", last)
	}
	filterRows := page(fmt.Sprintf("select=5,%d,%d", len(cases)+2, lines))
	if len(filterRows) != 3 || !filterRows[1].Partial || filterRows[1].Level != 3 || filterRows[2].Line != lines {
		t.Fatalf("filtered original positions or continuation: %+v", filterRows)
	}
	block := f.get(t, fileRoute(c.ID, 1, false, "levels")+"?block=1")
	block.wantStatus(t, http.StatusOK)
	within := (lines - 1) % posts.LogLevelBlockLines
	if len(block.body) != posts.LogLevelBlockBytes || (block.body[within/2]>>(4*(within%2)))&15 != 5 {
		t.Fatal("worker level index disagrees with the last source line")
	}
	bounds := f.get(t, fileRoute(c.ID, 1, false, "page")+"?bounds=1,2")
	var span struct{ Start, End int }
	if err := json.Unmarshal([]byte(bounds.body), &span); err != nil || span.Start != 0 ||
		source[span.Start:span.End] != "\uFEFF"+cases[0].line+"\r\n"+cases[1].line+"\n" {
		t.Fatalf("copy boundaries: %+v, %v", span, err)
	}
	r := f.get(t, fileRoute(c.ID, 1, false, "original"))
	if r.body != source {
		t.Fatal("download changed source bytes")
	}
	empty := saveLog(t, f, a, posts.VisibilityLink, posts.StatusPublished, "")
	emptyPost, err := f.svc.Get(t.Context(), a, empty.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, postPath(emptyPost)).wantContains(t, "This file is empty.", fileRoute(empty.ID, 1, false, "original"))
}

func TestLogDerivativesRespectCurrentAudience(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	a := posts.Actor{UserID: f.alice.id, TeamID: f.design.ID}
	shared := saveLog(t, f.fixture, a, posts.VisibilityTeam, posts.StatusPublished, "ERROR initial\n")
	link := saveLog(t, f.fixture, a, posts.VisibilityLink, posts.StatusPublished, "INFO shared")
	draft := saveLog(t, f.fixture, a, posts.VisibilityLink, posts.StatusDraft, "INFO draft")
	pages := []string{"page?select=1", "levels?block=0", "page?bounds=1,1", "original"}
	for _, page := range pages {
		f.getAs(t, &f.bob, fileRoute(shared.ID, 1, false, page)).wantStatus(t, http.StatusOK)
		f.getAs(t, &f.bob, fileRoute(shared.ID, 1, true, page)).wantStatus(t, http.StatusNotFound)
		f.getAs(t, &f.dave, fileRoute(shared.ID, 1, false, page)).wantStatus(t, http.StatusNotFound)
		f.getAs(t, nil, fileRoute(draft.ID, 1, false, page)).wantStatus(t, http.StatusNotFound)
	}
	current := "WARN rotated\x1b\n"
	if _, err := f.svc.UpdateArtifactFile(t.Context(), posts.UpdateInput{
		Actor: a, ID: shared.ID, ExpectedVersion: 1,
	}, posts.FormatLog, &posts.FileSource{Text: &current}, posts.ValidateLog); err != nil {
		t.Fatal(err)
	}
	for _, page := range pages {
		f.getAs(t, &f.bob, fileRoute(shared.ID, 1, false, page)).wantStatus(t, http.StatusConflict)
		f.getAs(t, &f.alice, fileRoute(shared.ID, 1, true, page)).wantStatus(t, http.StatusOK)
	}
	if err := f.env.Identity.SetDisabled(t.Context(), f.adminID, f.bob.id, true); err != nil {
		t.Fatal(err)
	}
	for _, page := range pages {
		f.getAs(t, &f.bob, fileRoute(shared.ID, 2, false, page)).wantStatus(t, http.StatusNotFound)
	}
	if err := f.env.Identity.SetDisabled(t.Context(), f.adminID, f.bob.id, false); err != nil {
		t.Fatal(err)
	}
	f.bob.session = f.env.Session(t, f.bob.id)
	if _, err := f.env.Identity.RemoveTeamMember(t.Context(), f.alice.id, f.design.ID, f.bob.id, false); err != nil {
		t.Fatal(err)
	}
	for _, page := range pages {
		f.getAs(t, &f.bob, fileRoute(shared.ID, 2, false, page)).wantStatus(t, http.StatusNotFound)
		f.getAs(t, &f.bob, fileRoute(link.ID, 1, false, page)).wantStatus(t, http.StatusOK)
	}
	if _, err := f.svc.SetVisibility(t.Context(), a, link.ID, posts.VisibilityPrivate, "test"); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, fileRoute(link.ID, 1, false, "levels?block=0")).wantStatus(t, http.StatusNotFound)
}
