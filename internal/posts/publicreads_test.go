package posts_test

import (
	"errors"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

// Public reads follow the product mode wired into the service, not the
// engine or database: one database serves them with deployed wiring and
// hides them with local wiring; the local harness hides them.
// Owner-scoped reads, cross-user isolation and the empty-owner check hold
// in every mode.
func TestPublicReadsFollowMode(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, f fixture, svc *posts.Service, publicReads bool) {
		ctx := t.Context()
		// A link post written while public reads were on (local stores none).
		vis := posts.VisibilityLink
		if f.local {
			vis = posts.VisibilityPrivate
		}
		mine := f.create(t, posts.CreateInput{Title: "Mine", Status: posts.StatusPublished, Visibility: vis})
		theirsPrivate := f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "Theirs private",
			Status: posts.StatusPublished, Visibility: posts.VisibilityPrivate})

		got, err := svc.GetPublic(ctx, mine.ID)
		if publicReads {
			if err != nil || got.ID != mine.ID {
				t.Errorf("GetPublic = %q, %v; want %q", got.ID, err, mine.ID)
			}
		} else {
			if !errors.Is(err, posts.ErrNotFound) {
				t.Errorf("GetPublic = %q, %v; want ErrNotFound", got.ID, err)
			}
		}
		if _, err := svc.GetPublic(ctx, theirsPrivate.ID); !errors.Is(err, posts.ErrNotFound) {
			t.Errorf("GetPublic(other's private) = %v, want ErrNotFound", err)
		}
		if p, err := svc.Get(ctx, f.act(f.owner), mine.ID); err != nil || p.ID != mine.ID {
			t.Errorf("owner Get = %q, %v", p.ID, err)
		}
		if _, err := svc.Get(ctx, f.act(f.owner), theirsPrivate.ID); !errors.Is(err, posts.ErrNotFound) {
			t.Errorf("owner Get(other's) = %v, want ErrNotFound", err)
		}
	}
	t.Run("deployed", func(t *testing.T) {
		t.Parallel()
		f := newEnvFixture(t, testkit.NewDeployedSQLite(t, fixtureOptions()))
		check(t, f, f.svc, true)
	})
	// Local wiring on the same deployed database hides them.
	t.Run("local wiring", func(t *testing.T) {
		t.Parallel()
		f := newEnvFixture(t, testkit.NewDeployedSQLite(t, fixtureOptions()))
		check(t, f, posts.NewService(f.db, f.env.Search, posts.Options{Now: f.clock.Now}), false)
	})
	t.Run("local", func(t *testing.T) {
		t.Parallel()
		f := newSQLiteFixture(t)
		check(t, f, f.svc, false)
	})
}
