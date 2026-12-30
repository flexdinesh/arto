package posts

import (
	"context"
	"fmt"
)

// InstanceStats are content counts across every owner.
type InstanceStats struct {
	Posts         int
	Published     int
	LinkPublished int // published with visibility link: readable by anyone with the link
	Personas      int // not archived
}

// InstanceStats returns aggregate counts over all owners' posts and personas.
// It is one of the few ops not scoped to an owner and returns counts only,
// never content.
func (s *Service) InstanceStats(ctx context.Context) (InstanceStats, error) {
	var st InstanceStats
	err := s.db.Read.QueryRowContext(ctx, `
		SELECT count(*),
			count(*) FILTER (WHERE status = 'published'),
			count(*) FILTER (WHERE status = 'published' AND visibility = 'link'),
			(SELECT count(*) FROM personas WHERE archived_at IS NULL)
		FROM posts p WHERE `+activeFormat("p")).Scan(&st.Posts, &st.Published, &st.LinkPublished, &st.Personas)
	if err != nil {
		return InstanceStats{}, fmt.Errorf("posts: instance stats: %w", err)
	}
	return st, nil
}

// TeamCount is one team's artifact counts. Counts only, never content.
type TeamCount struct {
	Artifacts int // every post in the team, drafts included
	Published int
}

// TeamCounts returns artifact counts per team id for teams with any post;
// teams without posts are absent. Like InstanceStats it is a global
// aggregate for instance admins: no owner or team scope, no titles, no
// authors.
func (s *Service) TeamCounts(ctx context.Context) (map[string]TeamCount, error) {
	rows, err := s.db.Read.QueryContext(ctx, `
		SELECT team_id, count(*), count(*) FILTER (WHERE status = 'published')
		FROM posts p WHERE `+activeFormat("p")+` GROUP BY team_id`)
	if err != nil {
		return nil, fmt.Errorf("posts: team counts: %w", err)
	}
	defer rows.Close()
	out := map[string]TeamCount{}
	for rows.Next() {
		var (
			id string
			c  TeamCount
		)
		if err := rows.Scan(&id, &c.Artifacts, &c.Published); err != nil {
			return nil, fmt.Errorf("posts: team counts: %w", err)
		}
		out[id] = c
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("posts: team counts: %w", err)
	}
	return out, nil
}
