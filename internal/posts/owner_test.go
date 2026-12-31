package posts_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

// TestOwnerScoping checks that every op hides another owner's posts and
// personas: lookups and mutations are ErrNotFound, lists come back empty.
func TestOwnerScoping(t *testing.T) {
	runContentBoundary(t, checkOwnerScoping)
}

func checkOwnerScoping(t *testing.T, f fixture) {
	ctx := context.Background()
	mine := f.create(t, posts.CreateInput{Title: "quokka notes"})
	draft := f.create(t, posts.CreateInput{Title: "quokka draft", Status: posts.StatusDraft})
	// The other owner can also use the handle "alice".
	f.persona(t, f.other, "alice", "Other Alice")
	theirs := f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "alice", Title: "quokka theirs"})

	notFound := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, posts.ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
	_, err := f.svc.Get(ctx, f.act(f.other), mine.ID)
	notFound("Get", err)
	_, err = f.svc.GetReadable(ctx, f.other, mine.ID)
	notFound("GetReadable", err)
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.other), ID: mine.ID, Title: ptr("hijacked")})
	notFound("Update", err)
	_, err = f.svc.SetStatus(ctx, f.act(f.other), draft.ID, posts.StatusPublished, "web")
	notFound("SetStatus", err)
	_, err = f.svc.Revisions(ctx, f.act(f.other), mine.ID)
	notFound("Revisions", err)
	_, err = f.svc.Revision(ctx, f.act(f.other), mine.ID, 1)
	notFound("Revision", err)
	notFound("Delete", f.svc.Delete(ctx, f.act(f.other), mine.ID))
	_, err = f.svc.Persona(ctx, f.other, "zzz-none")
	notFound("Persona", err)
	f.persona(t, f.owner, "solo", "Solo")
	_, err = f.svc.Persona(ctx, f.other, "solo")
	notFound("Persona(other's)", err)
	_, err = f.svc.UpdatePersona(ctx, f.other, "solo", posts.PersonaInput{Handle: "solo", Name: "Taken"})
	notFound("UpdatePersona", err)
	_, err = f.svc.SetPersonaArchived(ctx, f.other, "solo", true)
	notFound("SetPersonaArchived", err)
	notFound("DeletePersona", f.svc.DeletePersona(ctx, f.other, "solo"))

	// Nothing above changed the owner's content.
	got, err := f.svc.Get(ctx, f.act(f.owner), mine.ID)
	if err != nil || got.Title != "quokka notes" || got.Version != 1 {
		t.Fatalf("owner's post = %+v %v", got, err)
	}
	if d, err := f.svc.Get(ctx, f.act(f.owner), draft.ID); err != nil || d.Status != posts.StatusDraft {
		t.Fatalf("owner's draft = %+v %v", d, err)
	}
	if p, err := f.svc.Persona(ctx, f.owner, "solo"); err != nil || p.Name != "Solo" || p.Archived {
		t.Fatalf("owner's persona = %+v %v", p, err)
	}

	// Lists show only the caller's content; "alice" resolves per owner.
	only := func(name string, got []string, want string) {
		t.Helper()
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s = %v, want [%s]", name, got, want)
		}
	}
	for _, tc := range []struct {
		owner, want string
	}{{f.owner, mine.ID}, {f.other, theirs.ID}} {
		page, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(tc.owner), Persona: "alice"})
		if err != nil {
			t.Fatal(err)
		}
		only("Feed", postIDs(page.Posts), tc.want)
		res, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(tc.owner), Q: "quokka"})
		if err != nil {
			t.Fatal(err)
		}
		only("Search", hitIDs(res.Hits), tc.want)
		admin, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(tc.owner), Q: "quokka", Status: "published", Persona: "alice"})
		if err != nil {
			t.Fatal(err)
		}
		only("AdminList", postIDs(admin.Posts), tc.want)
		if admin.Total != 1 {
			t.Errorf("AdminList total = %d", admin.Total)
		} // Unfiltered lists also show only the caller's published post.
		all, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(tc.owner)})
		if err != nil {
			t.Fatal(err)
		}
		only("Feed (unfiltered)", postIDs(all.Posts), tc.want)
		admin, err = f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(tc.owner), Status: "published"})
		if err != nil {
			t.Fatal(err)
		}
		only("AdminList (unfiltered)", postIDs(admin.Posts), tc.want)
	}
	st, err := f.svc.Stats(ctx, f.act(f.other), posts.ScopeMine)
	if err != nil || st.Posts != 1 || st.Published != 1 || st.Drafts != 0 || st.Personas != 2 {
		t.Errorf("other's stats = %+v %v", st, err)
	}
	ps, err := f.svc.Personas(ctx, f.other, true)
	if err != nil || len(ps) != 2 || ps[0].Handle != "carol" || ps[1].Handle != "alice" || ps[1].PostCount != 1 {
		t.Errorf("other's personas = %+v %v", ps, err)
	}

	// The owner can still delete their own post afterwards.
	if err := f.svc.Delete(ctx, f.act(f.owner), mine.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Get(ctx, f.act(f.other), theirs.ID); err != nil {
		t.Errorf("other's post after owner delete: %v", err)
	}
}

func postIDs(ps []posts.Post) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return out
}

// TestEmptyOwnerIsInvalid checks every op refuses to run without an actor
// (user and team) or, for per-user ops, an owner.
func TestEmptyOwnerIsInvalid(t *testing.T) {
	runContentBoundary(t, checkEmptyOwnerIsInvalid)
}

func checkEmptyOwnerIsInvalid(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{})
	actorOps := map[string]func(a posts.Actor) error{
		"Create": func(a posts.Actor) error {
			_, err := f.svc.Create(ctx, posts.CreateInput{Actor: a, Persona: "alice", BodyMarkdown: "x"})
			return err
		},
		"Update": func(a posts.Actor) error {
			_, err := f.svc.Update(ctx, posts.UpdateInput{Actor: a, ID: p.ID, Title: ptr("x")})
			return err
		},
		"SetStatus": func(a posts.Actor) error {
			_, err := f.svc.SetStatus(ctx, a, p.ID, posts.StatusDraft, "")
			return err
		},
		"SetVisibility": func(a posts.Actor) error {
			_, err := f.svc.SetVisibility(ctx, a, p.ID, posts.VisibilityPrivate, "")
			return err
		},
		"SetArchived": func(a posts.Actor) error {
			_, err := f.svc.SetArchived(ctx, a, p.ID, true)
			return err
		},
		"Delete": func(a posts.Actor) error { return f.svc.Delete(ctx, a, p.ID) },
		"Get":    func(a posts.Actor) error { _, err := f.svc.Get(ctx, a, p.ID); return err },
		"Feed":   func(a posts.Actor) error { _, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: a}); return err },
		"Search": func(a posts.Actor) error {
			_, err := f.svc.Search(ctx, posts.SearchQuery{Actor: a, Q: "hello"})
			return err
		},
		"AdminList": func(a posts.Actor) error { _, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: a}); return err },
		"Revisions": func(a posts.Actor) error { _, err := f.svc.Revisions(ctx, a, p.ID); return err },
		"Revision":  func(a posts.Actor) error { _, err := f.svc.Revision(ctx, a, p.ID, 1); return err },
		"UsingMedia": func(a posts.Actor) error {
			_, err := f.svc.UsingMedia(ctx, a, "/media/0123456789abcdef01234567.png", 0)
			return err
		},
		"Stats": func(a posts.Actor) error { _, err := f.svc.Stats(ctx, a, posts.ScopeMine); return err },
		"DefaultVisibility": func(a posts.Actor) error {
			_, err := f.svc.DefaultVisibility(ctx, a)
			return err
		},
		"SetVisibilityOverride": func(a posts.Actor) error {
			return f.svc.SetVisibilityOverride(ctx, a, posts.VisibilityPrivate)
		},
		"DeletePrivateByAuthor": func(a posts.Actor) error {
			_, err := f.svc.DeletePrivateByAuthor(ctx, a, f.other)
			return err
		},
	}
	for name, op := range actorOps {
		t.Run(name, func(t *testing.T) {
			assertValidation(t, op(posts.Actor{TeamID: f.env.Team()}), "user")
			assertValidation(t, op(posts.Actor{UserID: f.owner}), "team")
		})
	}
	_, err := f.svc.GetReadable(ctx, "", p.ID)
	assertValidation(t, err, "user")
	ownerOps := map[string]func() error{
		"Check": func() error {
			_, err := f.svc.Check(ctx, "", posts.CheckInput{BodyMarkdown: "x"})
			return err
		},
		"Personas": func() error { _, err := f.svc.Personas(ctx, "", true); return err },
		"Persona":  func() error { _, err := f.svc.Persona(ctx, "", "alice"); return err },
		"CreatePersona": func() error {
			_, err := f.svc.CreatePersona(ctx, "", posts.PersonaInput{Handle: "new", Name: "New"})
			return err
		},
		"UpdatePersona": func() error {
			_, err := f.svc.UpdatePersona(ctx, "", "alice", posts.PersonaInput{Handle: "alice", Name: "A"})
			return err
		},
		"SetPersonaArchived": func() error {
			_, err := f.svc.SetPersonaArchived(ctx, "", "alice", true)
			return err
		},
		"DeletePersona":        func() error { return f.svc.DeletePersona(ctx, "", "alice") },
		"EnsureDefaultPersona": func() error { _, err := f.svc.EnsureDefaultPersona(ctx, "", "Me"); return err },
	}
	for name, op := range ownerOps {
		var ve *posts.ValidationError
		if err := op(); !errors.As(err, &ve) || ve.Field != "owner" {
			t.Errorf("%s: err = %v, want ValidationError on owner", name, err)
		}
	}
}

func TestRevisionsRecordVia(t *testing.T) {
	runContentBoundary(t, checkRevisionsRecordVia)
}

func checkRevisionsRecordVia(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{Via: "pat:laptop"})
	if _, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Title: ptr("edited"), Via: "  web  "}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetStatus(ctx, f.act(f.owner), p.ID, posts.StatusDraft, "pat:ci bot"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Summary: ptr("no via")}); err != nil {
		t.Fatal(err)
	}
	revs, err := f.svc.Revisions(ctx, f.act(f.owner), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range revs {
		got = append(got, r.Via)
	}
	if want := []string{"", "pat:ci bot", "web", "pat:laptop"}; !slices.Equal(got, want) {
		t.Errorf("vias newest first = %q, want %q", got, want)
	}
	r, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 3)
	if err != nil || r.Via != "pat:ci bot" || r.Status != posts.StatusDraft {
		t.Errorf("revision 3 = %+v %v", r, err)
	}
	_, err = f.svc.SetStatus(ctx, f.act(f.owner), p.ID, posts.StatusPublished, strings.Repeat("v", 129))
	assertValidation(t, err, "via")
}
