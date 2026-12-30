package posts_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

type published struct {
	owner, team, id, via string
}

// hookFixture is a posts service whose Events records each first publish
// once its transaction commits.
type hookFixture struct {
	svc   *posts.Service
	owner string
	act   posts.Actor
	mu    sync.Mutex
	calls []published
	fail  error // returned by the next event, then cleared
}

func (h *hookFixture) FirstPublishedTx(_ context.Context, tx *store.WriteTx, e posts.FirstPublished) error {
	h.mu.Lock()
	err := h.fail
	h.fail = nil
	h.mu.Unlock()
	if err != nil {
		return err
	}
	tx.AfterCommit(func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.calls = append(h.calls, published{e.AuthorID, e.TeamID, e.Post.ID, e.Via})
	})
	return nil
}

func newHookFixture(t *testing.T, env *testkit.Env) *hookFixture {
	t.Helper()
	h := &hookFixture{}
	h.svc = posts.NewService(env.DB, env.Search, posts.Options{Now: env.Clock.Now, Events: h})
	h.owner = env.Owner(t, "owner", "Owner").ID
	h.act = env.Actor(h.owner)
	env.Persona(t, h.owner, "alice", "Alice")
	return h
}

func (h *hookFixture) taken() []published {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.calls
	h.calls = nil
	return out
}

func TestFirstPublishedFiresOnceForTheFirstPublish(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		h := newHookFixture(t, env)
		ctx := context.Background()

		// Created published: fires with the credential.
		p, err := h.svc.Create(ctx, posts.CreateInput{Actor: h.act, Persona: "alice", Title: "Fixture artifact", BodyMarkdown: "hi", Via: "pat:laptop"})
		if err != nil {
			t.Fatal(err)
		}
		if got := h.taken(); len(got) != 1 || got[0] != (published{h.owner, h.act.TeamID, p.ID, "pat:laptop"}) {
			t.Fatalf("create published: calls = %+v", got)
		}

		// Edits, unpublish and republish never fire again.
		title := "Edited"
		if _, err := h.svc.Update(ctx, posts.UpdateInput{Actor: h.act, ID: p.ID, Title: &title, Via: "pat:laptop"}); err != nil {
			t.Fatal(err)
		}
		for _, st := range []posts.Status{posts.StatusDraft, posts.StatusPublished} {
			if _, err := h.svc.SetStatus(ctx, h.act, p.ID, st, "web"); err != nil {
				t.Fatal(err)
			}
		}
		if got := h.taken(); len(got) != 0 {
			t.Fatalf("edit/republish fired: %+v", got)
		}
	})
}

func TestFirstPublishedFiresWhenADraftIsPublished(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		h := newHookFixture(t, env)
		ctx := context.Background()
		draft := func() posts.Post {
			p, err := h.svc.Create(ctx, posts.CreateInput{Actor: h.act, Persona: "alice", Title: "Fixture artifact", BodyMarkdown: "hi", Status: posts.StatusDraft, Via: "pat:x"})
			if err != nil {
				t.Fatal(err)
			}
			return p
		}

		a := draft()
		if got := h.taken(); len(got) != 0 {
			t.Fatalf("draft create fired: %+v", got)
		}
		pub := posts.StatusPublished
		if _, err := h.svc.Update(ctx, posts.UpdateInput{Actor: h.act, ID: a.ID, Status: &pub, Via: "oauth:c1"}); err != nil {
			t.Fatal(err)
		}
		if got := h.taken(); len(got) != 1 || got[0] != (published{h.owner, h.act.TeamID, a.ID, "oauth:c1"}) {
			t.Fatalf("update publish: calls = %+v", got)
		}

		b := draft()
		if _, err := h.svc.SetStatus(ctx, h.act, b.ID, posts.StatusPublished, "web"); err != nil {
			t.Fatal(err)
		}
		if got := h.taken(); len(got) != 1 || got[0] != (published{h.owner, h.act.TeamID, b.ID, "web"}) {
			t.Fatalf("set status publish: calls = %+v", got)
		}
	})
}

// An event subscriber's error rolls the publish back: the post is not
// created, published or left half-written.
func TestFirstPublishedErrorRollsThePublishBack(t *testing.T) {
	t.Parallel()
	testkit.EachEngine(t, func(t *testing.T, env *testkit.Env) {
		h := newHookFixture(t, env)
		ctx := context.Background()
		boom := errors.New("enqueue failed")

		h.fail = boom
		if _, err := h.svc.Create(ctx, posts.CreateInput{Actor: h.act, Persona: "alice", Title: "Lost", BodyMarkdown: "hi", Via: "pat:x"}); !errors.Is(err, boom) {
			t.Fatalf("Create = %v, want %v", err, boom)
		}
		if st, err := h.svc.Stats(ctx, h.act, posts.ScopeMine); err != nil || st.Posts != 0 {
			t.Fatalf("rolled-back create left posts: %+v, %v", st, err)
		}

		p, err := h.svc.Create(ctx, posts.CreateInput{Actor: h.act, Persona: "alice", Title: "Fixture artifact", BodyMarkdown: "hi", Status: posts.StatusDraft, Via: "pat:x"})
		if err != nil {
			t.Fatal(err)
		}
		h.fail = boom
		if _, err := h.svc.SetStatus(ctx, h.act, p.ID, posts.StatusPublished, "pat:x"); !errors.Is(err, boom) {
			t.Fatalf("SetStatus = %v, want %v", err, boom)
		}
		if got, err := h.svc.Get(ctx, h.act, p.ID); err != nil || got.IsPublished() || !got.PublishedAt.IsZero() {
			t.Fatalf("rolled-back publish = %+v, %v", got, err)
		}
		if got := h.taken(); len(got) != 0 {
			t.Fatalf("rolled-back publishes fired: %+v", got)
		}

		// The next publish is the first one.
		if _, err := h.svc.SetStatus(ctx, h.act, p.ID, posts.StatusPublished, "pat:x"); err != nil {
			t.Fatal(err)
		}
		if got := h.taken(); len(got) != 1 || got[0] != (published{h.owner, h.act.TeamID, p.ID, "pat:x"}) {
			t.Fatalf("publish after rollback: calls = %+v", got)
		}
	})
}
