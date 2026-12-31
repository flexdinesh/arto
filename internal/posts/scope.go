package posts

import (
	"context"
	"fmt"
)

// The read rule (ADR 0042), in one place for every read path and both
// search indexes: an actor reads a post when the actor is a current,
// enabled member of the post's team and either wrote it or it is published
// with a visibility the team reads (team or link; drafts are author-only).
// With teams off only the installation team works and team reads as
// private.

// memberOf is true when the user in placeholder u is an enabled member of
// the team in column col.
func memberOf(col, u string) string {
	return "EXISTS (SELECT 1 FROM team_members tm JOIN users mu ON mu.id = tm.user_id AND mu.disabled_at IS NULL" +
		" WHERE tm.team_id = " + col + " AND tm.user_id = " + u + ")"
}

// installationTeam is the installation team's id, in SQL.
const installationTeam = "(SELECT team_id FROM installation WHERE id = 1)"

// readable lists the visibilities a member who is not the author reads:
// team and link with teams on, link only with teams off (team reads as
// private).
func readable(teams bool) string {
	if teams {
		return "('team', 'link')"
	}
	return "('link')"
}

// checkScope rejects an unknown scope.
func checkScope(sc Scope) error {
	switch sc {
	case "", ScopeMine, ScopeTeam:
		return nil
	}
	return invalid("scope", "must be mine or team")
}

// scopeWhere returns the conditions on posts aliased p that admit the posts
// of actor a's team under scope sc: always the team and the actor's
// membership (plus the installation team with teams off), then the actor's
// own posts, or with ScopeTeam and teams on, also the team's published team
// and link posts. Teams off, ScopeTeam lists own posts only: teammates'
// link posts are reachable by URL alone.
func scopeWhere(ar *args, a Actor, sc Scope, teams bool, p string) []string {
	u := ar.add(a.UserID)
	w := []string{p + ".team_id = " + ar.add(a.TeamID), memberOf(p+".team_id", u)}
	if !teams {
		w = append(w, p+".team_id = "+installationTeam)
	}
	if sc == ScopeTeam && teams {
		w = append(w, "("+p+".user_id = "+u+" OR ("+p+".status = 'published' AND "+p+".visibility IN "+readable(teams)+"))")
	} else {
		w = append(w, p+".user_id = "+u)
	}
	return w
}

// checkArchived rejects an unknown archived filter.
func checkArchived(v Archived) error {
	switch v {
	case "", ArchivedInclude, ArchivedOnly:
		return nil
	}
	return invalid("archived", "must be include or only")
}

// archivedWhere appends v's condition on posts aliased p to where.
func archivedWhere(where []string, v Archived, p string) []string {
	switch v {
	case ArchivedInclude:
		return where
	case ArchivedOnly:
		return append(where, p+".archived_at IS NOT NULL")
	default:
		return append(where, p+".archived_at IS NULL")
	}
}

// memberPost admits a reader by the post's team, independent of the team
// currently selected in the browser. The table alias is p for both web reads.
func (s *Service) memberPost(user string) string {
	where := memberOf("p.team_id", user) + " AND (p.user_id = " + user +
		" OR (p.status = 'published' AND p.visibility IN " + readable(s.teams) + "))"
	if !s.teams {
		where += " AND p.team_id = " + installationTeam
	}
	return where
}

const publicPost = "p.status = 'published' AND p.visibility = 'link' AND au.disabled_at IS NULL"

const activeFormats = "('page', 'slides', 'html', 'design', 'markdown', 'mermaid', 'txt', 'log', 'json', 'csv', 'image')"
const bodyIndexedFormats = "('page', 'slides', 'html', 'design', 'markdown', 'mermaid')"

// activeFormat limits surface queries to formats shipped end to end.
func activeFormat(alias string) string {
	return alias + ".format IN " + activeFormats
}

// bodyIndexedFormat is an explicit policy. Future formats default off.
func bodyIndexedFormat(alias string) string {
	return alias + ".format IN " + bodyIndexedFormats
}

func activeScopeWhere(ar *args, a Actor, sc Scope, teams bool, p string) []string {
	return append(scopeWhere(ar, a, sc, teams, p), activeFormat(p))
}

// requireMember returns ErrNotFound unless a.UserID is an enabled member of
// a.TeamID (and, with teams off, it is the installation team).
func requireMember(ctx context.Context, q querier, teams bool, a Actor) error {
	query := `SELECT count(*) FROM team_members tm JOIN users mu ON mu.id = tm.user_id AND mu.disabled_at IS NULL
		WHERE tm.team_id = $1 AND tm.user_id = $2`
	if !teams {
		query += ` AND tm.team_id = ` + installationTeam
	}
	var n int
	if err := q.QueryRowContext(ctx, query, a.TeamID, a.UserID).Scan(&n); err != nil {
		return fmt.Errorf("posts: check membership: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
