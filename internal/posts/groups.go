package posts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

type GroupKind string

const (
	Collection GroupKind = "collection"
	Series     GroupKind = "series"
)

// Group is a flat set of references. Items contains only readable metadata,
// never the source. Permissions describe the caller, not the creator.
type Group struct {
	ID, TeamID, CreatorID, CreatorName string
	Kind                               GroupKind
	Title, Description                 string
	Visibility                         Visibility
	Version, Count                     int
	UpdatedAt                          time.Time
	CanCurate, CanShare, CanDelete     bool
	Items                              []Post
}

func (g Group) Path() string {
	if g.Kind == Series {
		return "/s/" + g.ID
	}
	return "/c/" + g.ID
}

type GroupQuery struct {
	Actor         Actor
	Scope         Scope
	Kind          GroupKind
	Visibility    Visibility
	Q             string // part of the title
	Sort          string
	Offset, Limit int
	Preview       bool
}

// likeLiteral makes a LIKE pattern match its input as written.
var likeLiteral = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

const groupColumns = `SELECT g.id, g.team_id, g.user_id, gu.display_name, g.kind,
	g.title, g.description, g.visibility, g.version, g.updated_at,
	(SELECT count(*) FROM artifact_group_items gi WHERE gi.group_id = g.id)`

const groupFrom = ` FROM artifact_groups g JOIN users gu ON gu.id = g.user_id`

func scanGroup(row scanner, extra ...any) (Group, error) {
	var g Group
	dest := []any{&g.ID, &g.TeamID, &g.CreatorID, &g.CreatorName, &g.Kind, &g.Title, &g.Description,
		&g.Visibility, &g.Version, store.ScanTime(&g.UpdatedAt), &g.Count}
	err := row.Scan(append(dest, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	return g, err
}

// A link is not discoverable by other accounts when teams are off.
func (s *Service) groupScope(ar *args, a Actor, scope Scope) string {
	u := ar.add(a.UserID)
	where := "g.team_id = " + ar.add(a.TeamID) + " AND " + memberOf("g.team_id", u)
	if !s.teams {
		where += " AND g.team_id = " + installationTeam
	}
	access := "g.user_id = " + u
	if s.teams && scope == ScopeTeam {
		access += " OR g.visibility IN ('team','link')"
	}
	return where + " AND (" + access + ")"
}

func (s *Service) ListGroups(ctx context.Context, in GroupQuery) ([]Group, int, error) {
	if err := requireActor(in.Actor); err != nil {
		return nil, 0, err
	}
	if err := checkScope(in.Scope); err != nil {
		return nil, 0, err
	}
	var ar args
	where := s.groupScope(&ar, in.Actor, in.Scope)
	if in.Kind != "" {
		if in.Kind != Collection && in.Kind != Series {
			return nil, 0, invalid("kind", "must be collection or series")
		}
		where += " AND g.kind = " + ar.add(in.Kind)
	}
	if in.Visibility != "" {
		if !s.settable(in.Visibility) {
			return nil, 0, s.invalidVisibility()
		}
		if !s.teams && in.Visibility == VisibilityPrivate {
			where += " AND g.visibility IN ('team','private')"
		} else {
			where += " AND g.visibility = " + ar.add(in.Visibility)
		}
	}
	if q := singleLine(in.Q); q != "" {
		where += " AND lower(g.title) LIKE lower(" + ar.add("%"+likeLiteral.Replace(q)+"%") + `) ESCAPE '\'`
	}
	order, ok := adminSorts[in.Sort]
	if !ok || in.Sort == "published" {
		return nil, 0, invalid("sort", "must be updated, created or title")
	}
	if in.Offset < 0 {
		return nil, 0, invalid("offset", "must not be negative")
	}
	var total int
	if err := s.db.Read.QueryRowContext(ctx, "SELECT count(*)"+groupFrom+" WHERE "+where, ar...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := groupColumns + groupFrom + " WHERE " + where + " ORDER BY " + strings.ReplaceAll(order, "p.", "g.") +
		" LIMIT " + ar.add(feedLimit(in.Limit, maxAdminLimit)) + " OFFSET " + ar.add(in.Offset)
	rows, err := s.db.Read.QueryContext(ctx, query, ar...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var list []Group
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, g)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if in.Preview && len(list) > 0 {
		if err := s.groupPreviews(ctx, in, list); err != nil {
			return nil, 0, err
		}
	}
	return list, total, nil
}

// Load three readable labels per group in one round trip. Never read bodies
// or storage objects for the library.
func (s *Service) groupPreviews(ctx context.Context, in GroupQuery, list []Group) error {
	var ar args
	where := s.groupScope(&ar, in.Actor, in.Scope) + " AND " + strings.Join(activeScopeWhere(&ar, in.Actor, ScopeTeam, s.teams, "p"), " AND ")
	byID := make(map[string]*Group, len(list))
	var ids []string
	for i := range list {
		byID[list[i].ID] = &list[i]
		ids = append(ids, ar.add(list[i].ID))
	}
	rows, err := s.db.Read.QueryContext(ctx, `SELECT group_id,title,format FROM (
		SELECT gi.group_id,p.title,p.format,row_number() OVER
			(PARTITION BY gi.group_id ORDER BY gi.position,p.updated_at DESC,p.id DESC) AS n
		FROM artifact_groups g JOIN artifact_group_items gi ON gi.group_id=g.id
		JOIN posts p ON p.id=gi.post_id WHERE `+where+` AND g.id IN (`+strings.Join(ids, ",")+`)
		) previews WHERE n<=3 ORDER BY group_id,n`, ar...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p Post
		if err := rows.Scan(&id, &p.Title, &p.Format); err != nil {
			return err
		}
		g := byID[id]
		g.Items = append(g.Items, p)
	}
	return rows.Err()
}

// Group is scoped to the caller's selected team, even for an unlisted group.
func (s *Service) Group(ctx context.Context, a Actor, id, order string) (Group, error) {
	if err := requireActor(a); err != nil {
		return Group{}, err
	}
	return s.loadGroup(ctx, s.db.Read, a, id, order)
}

// ReadableGroup is for the web only. Resolve the membership on this group's
// team, or accept the group link and independently require public posts.
func (s *Service) ReadableGroup(ctx context.Context, user, id, order string) (Group, error) {
	if user != "" {
		g, err := s.loadGroup(ctx, s.db.Read, Actor{UserID: user}, id, order)
		if !errors.Is(err, ErrNotFound) {
			return g, err
		}
	}
	if !s.publicReads {
		return Group{}, ErrNotFound
	}
	return s.loadGroup(ctx, s.db.Read, Actor{}, id, order)
}

func (s *Service) loadGroup(ctx context.Context, q querier, a Actor, id, order string) (Group, error) {
	sort, ok := adminSorts[order]
	if !ok {
		return Group{}, invalid("sort", "must be updated, created, published or title")
	}
	var ar args
	where := "g.id = " + ar.add(id)
	admin := "false"
	if a.UserID == "" {
		where += " AND g.visibility = 'link' AND gu.disabled_at IS NULL"
		if !s.teams {
			where += " AND g.team_id = " + installationTeam
		}
	} else {
		if a.TeamID == "" {
			u := ar.add(a.UserID)
			where += " AND " + memberOf("g.team_id", u)
			if s.teams {
				where += " AND (g.user_id = " + u + " OR g.visibility IN ('team','link'))"
			} else {
				where += " AND g.team_id = " + installationTeam + " AND g.user_id = " + u
			}
		} else {
			where += " AND " + s.groupScope(&ar, a, ScopeTeam)
		}
		admin = `EXISTS (SELECT 1 FROM team_members gm WHERE gm.team_id = g.team_id AND gm.role = 'admin' AND gm.user_id = ` + ar.add(a.UserID) + `)`
	}
	var isAdmin bool
	g, err := scanGroup(q.QueryRowContext(ctx, groupColumns+", "+admin+groupFrom+" WHERE "+where, ar...), &isAdmin)
	if err != nil {
		return Group{}, err
	}
	g.CanCurate = a.UserID != ""
	g.CanShare = g.CanCurate && g.CreatorID == a.UserID
	g.CanDelete = g.CanShare || isAdmin
	if g.Kind == Series {
		sort = "gi.position"
	}
	var ia args
	cond := "g.id = " + ia.add(id) + " AND g.version = " + ia.add(g.Version) + " AND " + activeFormat("p")
	if g.CanCurate {
		a.TeamID = g.TeamID
		cond += " AND " + s.groupScope(&ia, a, ScopeTeam) + " AND " + strings.Join(scopeWhere(&ia, a, ScopeTeam, s.teams, "p"), " AND ")
	} else {
		cond += " AND g.visibility = 'link' AND gu.disabled_at IS NULL AND " + publicPost
	}
	g.Items, err = queryPosts(ctx, q, metadataSelect+postFrom+`
		JOIN artifact_group_items gi ON gi.post_id = p.id
		JOIN artifact_groups g ON g.id = gi.group_id JOIN users gu ON gu.id = g.user_id
		WHERE `+cond+" ORDER BY "+sort, ia...)
	if !g.CanCurate {
		g.Count = len(g.Items)
	}
	return g, err
}

// GroupRef is one artifact's place in a group. Part is its one-based place
// among the series parts the caller can read, 0 in a collection, and Total
// the number of readable artifacts in the group.
type GroupRef struct {
	ID          string
	Kind        GroupKind
	Title       string
	Part, Total int
}

func (g GroupRef) Path() string { return Group{ID: g.ID, Kind: g.Kind}.Path() }

// GroupsFor lists the groups holding each of postIDs that the actor can
// open, by artifact: its series first, then collections by latest update.
// It is member-only. Never derive a group URL from a public post.
func (s *Service) GroupsFor(ctx context.Context, a Actor, postIDs []string) (map[string][]GroupRef, error) {
	if err := requireActor(a); err != nil {
		return nil, err
	}
	out := make(map[string][]GroupRef)
	if len(postIDs) == 0 {
		return out, nil
	}
	var ar args
	where := s.groupScope(&ar, a, ScopeTeam) + " AND " + strings.Join(activeScopeWhere(&ar, a, ScopeTeam, s.teams, "p"), " AND ")
	marks := make([]string, 0, len(postIDs))
	for _, id := range postIDs {
		marks = append(marks, ar.add(id))
	}
	ids := strings.Join(marks, ",")
	// Stored positions keep gaps after a deletion, so number the parts here.
	rows, err := s.db.Read.QueryContext(ctx, `SELECT post_id,id,kind,title,part,total FROM (
		SELECT gi.post_id,g.id,g.kind,g.title,g.updated_at,
			CASE WHEN g.kind='series' THEN row_number() OVER (PARTITION BY g.id ORDER BY gi.position) ELSE 0 END AS part,
			count(*) OVER (PARTITION BY g.id) AS total
		FROM artifact_groups g JOIN artifact_group_items gi ON gi.group_id=g.id
		JOIN posts p ON p.id=gi.post_id WHERE `+where+`
			AND g.id IN (SELECT group_id FROM artifact_group_items WHERE team_id=`+ar.add(a.TeamID)+` AND post_id IN (`+ids+`))
		) refs WHERE post_id IN (`+ids+`)
		ORDER BY post_id,CASE WHEN kind='series' THEN 0 ELSE 1 END,updated_at DESC,id`, ar...)
	if err != nil {
		return nil, fmt.Errorf("posts: groups of artifacts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var post string
		var g GroupRef
		if err := rows.Scan(&post, &g.ID, &g.Kind, &g.Title, &g.Part, &g.Total); err != nil {
			return nil, fmt.Errorf("posts: groups of artifacts: %w", err)
		}
		out[post] = append(out[post], g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("posts: groups of artifacts: %w", err)
	}
	return out, nil
}
