package admin

import (
	"net/http"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
)

type overviewPage struct {
	Accounts identity.UserStats
	Posts    posts.InstanceStats
	Media    media.InstanceStats
	// TeamRows are the first overviewTeams teams by name, with counts, and
	// TeamTotal is how many there are (both zero while teams are off).
	TeamRows  []teamRow
	TeamTotal int
}

// overviewTeams caps the overview's Teams panel; Teams lists them all.
const overviewTeams = 8

// overviewData is Admin's first page: account counts, then content
// counts across every member and, with teams on, per-team counts
// (aggregates only, never content).
func (h *Handler) overviewData(r *http.Request) (overviewPage, error) {
	ctx, actorID := r.Context(), actor(r).ID
	accounts, err := h.identity.Stats(ctx, actorID)
	if err != nil {
		return overviewPage{}, err
	}
	ps, err := h.posts.InstanceStats(ctx)
	if err != nil {
		return overviewPage{}, err
	}
	ms, err := h.media.InstanceStats(ctx)
	if err != nil {
		return overviewPage{}, err
	}
	page := overviewPage{Accounts: accounts, Posts: ps, Media: ms}
	if h.identity.TeamsEnabled() {
		rows, err := h.teamRows(r, actorID)
		if err != nil {
			return overviewPage{}, err
		}
		page.TeamTotal = len(rows)
		page.TeamRows = rows[:min(len(rows), overviewTeams)]
	}
	return page, nil
}
