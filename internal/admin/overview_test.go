package admin_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

// TestOverviewCounts: admins see account and content counts across every
// member, never links into anyone's content.
func TestOverviewCounts(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		mia := f.member(t, "mia@example.com", "Mia Member")
		bo := f.member(t, "bo@example.com", "Bo Member")
		f.googleAdmin(t, "bea@example.com", "Bea Admin")
		if err := f.identity.SetDisabled(ctx, f.admin.ID, bo.ID, true); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.identity.InviteToTeam(ctx, f.admin.ID, f.env.InstallationTeam(t).ID, "next@example.com", identity.TeamMember); err != nil {
			t.Fatal(err)
		}

		f.env.Persona(t, f.admin.ID, "root-voice", "Root voice")
		f.env.Persona(t, mia.ID, "mia-voice", "Mia voice")
		f.env.Post(t, posts.CreateInput{Actor: f.env.Actor(f.admin.ID), Persona: "root-voice", Title: "One", Status: posts.StatusPublished})
		f.env.Post(t, posts.CreateInput{Actor: f.env.Actor(mia.ID), Persona: "mia-voice", Title: "Two", Status: posts.StatusPublished})
		f.env.Post(t, posts.CreateInput{Actor: f.env.Actor(mia.ID), Persona: "mia-voice", Title: "Three", Status: posts.StatusDraft})
		f.env.Image(t, f.env.MediaOwner(f.admin.ID), 4, 4, "a")
		f.env.Image(t, f.env.MediaOwner(mia.ID), 5, 5, "b")

		r := f.get(t, apiPrefix+"/admin")
		wantStatus(t, r, http.StatusOK)
		wantContains(t, r.body, `"members":2`, `"admins":2`, `"disabled":1`, `"activeInvites":1`,
			`"published":2`, `"posts":3`, `"images":2`)
		// Counts, never anyone's content.
		wantNotContains(t, r.body, "One", "Two", "Three", mia.Email)
	})
}
