package posts_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/posts"
)

func handles(ps []posts.Persona) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.Handle)
	}
	return out
}

func TestPersonaCRUD(t *testing.T) {
	runContentBoundary(t, checkPersonaCRUD)
}

func checkPersonaCRUD(t *testing.T, f fixture) {
	ctx := context.Background()

	got, err := f.svc.CreatePersona(ctx, f.owner, posts.PersonaInput{
		Handle: " @Explainer ", Name: "  The   Explainer ",
		Brief: "\r\n  Plain words.\r\nShort sentences.\rNo jargon.  \n\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := posts.Persona{
		Handle: "explainer", Name: "The Explainer", Brief: "Plain words.\nShort sentences.\nNo jargon.",
		CreatedAt: f.clock.Now(), UpdatedAt: f.clock.Now(),
	}
	if got != want {
		t.Fatalf("created = %+v, want %+v", got, want)
	}
	if p, err := f.svc.Persona(ctx, f.owner, "@EXPLAINER"); err != nil || p != want {
		t.Fatalf("Persona = %+v %v", p, err)
	}
	_, err = f.svc.CreatePersona(ctx, f.owner, posts.PersonaInput{Handle: "explainer", Name: "Again"})
	if !errors.Is(err, posts.ErrConflict) {
		t.Fatalf("duplicate err = %v, want ErrConflict", err)
	}
	// Handles are unique per owner, not globally.
	if _, err := f.svc.CreatePersona(ctx, f.other, posts.PersonaInput{Handle: "explainer", Name: "Mine"}); err != nil {
		t.Fatalf("other owner's explainer: %v", err)
	}

	for _, tc := range []struct {
		field string
		in    posts.PersonaInput
	}{
		{"handle", posts.PersonaInput{Handle: "x", Name: "X"}},
		{"handle", posts.PersonaInput{Handle: "-dash", Name: "X"}},
		{"handle", posts.PersonaInput{Handle: strings.Repeat("h", 33), Name: "X"}},
		{"name", posts.PersonaInput{Handle: "noname", Name: "   "}},
		{"name", posts.PersonaInput{Handle: "longname", Name: strings.Repeat("n", 65)}},
		{"brief", posts.PersonaInput{Handle: "longbrief", Name: "X", Brief: strings.Repeat("b", 2001)}},
	} {
		_, err := f.svc.CreatePersona(ctx, f.owner, tc.in)
		assertValidation(t, err, tc.field)
	}
	if _, err := f.svc.CreatePersona(ctx, f.owner, posts.PersonaInput{
		Handle: strings.Repeat("h", 32), Name: strings.Repeat("n", 64), Brief: strings.Repeat("é", 2000),
	}); err != nil {
		t.Fatalf("max lengths: %v", err)
	}

	f.clock.Advance(time.Minute)
	upd, err := f.svc.UpdatePersona(ctx, f.owner, "explainer", posts.PersonaInput{Handle: "teacher", Name: "The Teacher", Brief: "Patient."})
	if err != nil {
		t.Fatal(err)
	}
	if upd.Handle != "teacher" || upd.Name != "The Teacher" || upd.Brief != "Patient." ||
		!upd.CreatedAt.Equal(want.CreatedAt) || !upd.UpdatedAt.Equal(f.clock.Now()) {
		t.Errorf("updated = %+v", upd)
	}
	if _, err := f.svc.Persona(ctx, f.owner, "explainer"); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("old handle err = %v", err)
	}
	_, err = f.svc.UpdatePersona(ctx, f.owner, "teacher", posts.PersonaInput{Handle: "alice", Name: "Clash"})
	if !errors.Is(err, posts.ErrConflict) {
		t.Errorf("rename clash err = %v, want ErrConflict", err)
	}
	_, err = f.svc.UpdatePersona(ctx, f.owner, "nobody", posts.PersonaInput{Handle: "nobody", Name: "N"})
	if !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("update missing err = %v", err)
	}
	_, err = f.svc.UpdatePersona(ctx, f.owner, "teacher", posts.PersonaInput{Handle: "teacher", Name: ""})
	assertValidation(t, err, "name")

	if err := f.svc.DeletePersona(ctx, f.owner, strings.Repeat("h", 32)); err != nil {
		t.Fatalf("delete unused: %v", err)
	}
	if err := f.svc.DeletePersona(ctx, f.owner, "nobody"); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("delete missing err = %v", err)
	}
	f.create(t, posts.CreateInput{Persona: "teacher", Status: posts.StatusDraft})
	if err := f.svc.DeletePersona(ctx, f.owner, "teacher"); !errors.Is(err, posts.ErrConflict) {
		t.Errorf("delete used err = %v, want ErrConflict", err)
	}
	p, err := f.svc.Persona(ctx, f.owner, "teacher")
	if err != nil || p.PostCount != 1 {
		t.Errorf("teacher = %+v %v (draft counts as a post)", p, err)
	}
}

func TestPersonaArchive(t *testing.T) {
	runContentBoundary(t, checkPersonaArchive)
}

func checkPersonaArchive(t *testing.T, f fixture) {
	ctx := context.Background()
	f.persona(t, f.owner, "zed", "Aardvark") // sorts first by name
	post := f.create(t, posts.CreateInput{Persona: "alice"})

	f.clock.Advance(time.Minute)
	a, err := f.svc.SetPersonaArchived(ctx, f.owner, "alice", true)
	if err != nil || !a.Archived || !a.UpdatedAt.Equal(f.clock.Now()) {
		t.Fatalf("archived = %+v %v", a, err)
	}
	f.clock.Advance(time.Minute)
	if again, err := f.svc.SetPersonaArchived(ctx, f.owner, "alice", true); err != nil || !again.UpdatedAt.Equal(a.UpdatedAt) {
		t.Errorf("re-archive should be a no-op: %+v %v", again, err)
	}

	active, err := f.svc.Personas(ctx, f.owner, false)
	if err != nil || strings.Join(handles(active), ",") != "zed" {
		t.Errorf("active = %v %v", handles(active), err)
	}
	all, err := f.svc.Personas(ctx, f.owner, true)
	if err != nil || strings.Join(handles(all), ",") != "zed,alice" {
		t.Errorf("all = %v %v (active first)", handles(all), err)
	}

	// Archived personas cannot write new posts; the error lists active handles.
	_, err = f.svc.Create(ctx, posts.CreateInput{Actor: f.act(f.owner), Persona: "alice", Title: "Draft", BodyMarkdown: "x"})
	assertValidation(t, err, "persona")
	if want := `persona: unknown persona "alice"; use one of: zed`; err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
	// Existing posts keep their persona, and may keep it on update.
	got, err := f.svc.Get(ctx, f.act(f.owner), post.ID)
	if err != nil || !got.Persona.Archived || got.Persona.Handle != "alice" {
		t.Errorf("post persona = %+v %v", got.Persona, err)
	}
	if _, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: post.ID, Persona: ptr("alice"), Title: ptr("kept")}); err != nil {
		t.Errorf("update keeping archived persona: %v", err)
	}
	// Moving a post to an archived persona is refused.
	moved, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: post.ID, Persona: ptr("zed")})
	if err != nil || moved.Persona.Handle != "zed" {
		t.Fatalf("move = %+v %v", moved.Persona, err)
	}
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: post.ID, Persona: ptr("alice")})
	assertValidation(t, err, "persona")

	if _, err := f.svc.SetPersonaArchived(ctx, f.owner, "zed", true); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Create(ctx, posts.CreateInput{Actor: f.act(f.owner), Persona: "zed", Title: "Draft", BodyMarkdown: "x"})
	if want := `persona: unknown persona "zed"; create one in settings`; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	_, err = f.svc.Create(ctx, posts.CreateInput{Actor: f.act(f.owner), Title: "Draft", BodyMarkdown: "x"})
	if want := `persona: required; create one in settings`; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}

	if a, err := f.svc.SetPersonaArchived(ctx, f.owner, "alice", false); err != nil || a.Archived {
		t.Fatalf("unarchived = %+v %v", a, err)
	}
	f.create(t, posts.CreateInput{Persona: "alice"})
	if _, err := f.svc.SetPersonaArchived(ctx, f.owner, "nobody", true); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("archive missing err = %v", err)
	}
}

func TestPersonaRenameReindexesSearch(t *testing.T) {
	runContentBoundary(t, checkPersonaRenameReindexesSearch)
}

func checkPersonaRenameReindexesSearch(t *testing.T, f fixture) {
	ctx := context.Background()
	f.persona(t, f.owner, "bob", "Old Name")
	a := f.create(t, posts.CreateInput{Persona: "bob"})
	b := f.create(t, posts.CreateInput{Persona: "bob", Status: posts.StatusDraft})
	f.create(t, posts.CreateInput{Persona: "alice"})

	search := func(q string) []string {
		t.Helper()
		res, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: q})
		if err != nil {
			t.Fatal(err)
		}
		return hitIDs(res.Hits)
	}
	adminHits := func(q string) int {
		t.Helper()
		page, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Q: q})
		if err != nil {
			t.Fatal(err)
		}
		return page.Total
	}
	if got := search("old name"); len(got) != 1 {
		t.Fatalf("before rename hits = %v", got)
	}
	if _, err := f.svc.UpdatePersona(ctx, f.owner, "bob", posts.PersonaInput{Handle: "robert", Name: "Zebulon Quux"}); err != nil {
		t.Fatal(err)
	}
	if got := search("zebulon"); len(got) != 1 || got[0] != a.ID {
		t.Errorf("zebulon hits = %v, want %s", got, a.ID)
	}
	if got := search("robert"); len(got) != 1 {
		t.Errorf("new handle hits = %v", got)
	}
	if n := adminHits("zebulon"); n != 2 {
		t.Errorf("admin zebulon total = %d, want 2 (draft %s included)", n, b.ID)
	}
	for _, q := range []string{"old name", "bob"} {
		if got := search(q); len(got) != 0 {
			t.Errorf("%q hits = %v after rename", q, got)
		}
	}
}

func hitIDs(hits []posts.SearchHit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, h.ID)
	}
	return out
}

func TestEnsureDefaultPersona(t *testing.T) {
	runContentBoundary(t, checkEnsureDefaultPersona)
}

func checkEnsureDefaultPersona(t *testing.T, f fixture) {
	ctx := context.Background()
	for i, tc := range []struct{ name, handle string }{
		{"  O'Brien_Smith!! ", "o-brien_smith"},
		{"日本語", "me"},
		{strings.Repeat("abc ", 15), "abc-abc-abc-abc-abc-abc-abc-abc"},
	} {
		u := f.env.Owner(t, fmt.Sprintf("user%d", i), tc.name)
		p, err := f.svc.EnsureDefaultPersona(ctx, u.ID, u.DisplayName)
		if err != nil {
			t.Fatalf("%q: %v", tc.name, err)
		}
		// The persona takes the owner's name as a single line (identity has
		// already collapsed deployed display names; local owners keep theirs).
		if p.Handle != tc.handle || p.Name != strings.Join(strings.Fields(u.DisplayName), " ") || p.Archived {
			t.Errorf("%q: persona = %+v, want handle %q", tc.name, p, tc.handle)
		}
		// Idempotent: a second call creates nothing.
		again, err := f.svc.EnsureDefaultPersona(ctx, u.ID, "Another Name")
		if err != nil || again != p {
			t.Errorf("%q: second call = %+v %v, want %+v", tc.name, again, err, p)
		}
		if all, _ := f.svc.Personas(ctx, u.ID, true); len(all) != 1 {
			t.Errorf("%q: personas = %v", tc.name, handles(all))
		}
	}

	// An owner with only archived personas gets no new default.
	if _, err := f.svc.SetPersonaArchived(ctx, f.other, "carol", true); err != nil {
		t.Fatal(err)
	}
	p, err := f.svc.EnsureDefaultPersona(ctx, f.other, "Other")
	if err != nil || p.Handle != "carol" || !p.Archived {
		t.Errorf("archived-only owner = %+v %v", p, err)
	}
	_, err = f.svc.EnsureDefaultPersona(ctx, "", "x")
	assertValidation(t, err, "owner")
}
