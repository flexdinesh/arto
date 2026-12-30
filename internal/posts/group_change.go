package posts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// GroupChange edits one group. Version is mandatory except on create.
// Position is a one-based destination in a series, not a stored SQL key.
// With PostID, create starts the group with that artifact or makes nothing.
type GroupChange struct {
	Actor              Actor
	Action, ID         string
	Version            int
	Kind               GroupKind
	Title, Description string
	Visibility         Visibility
	ApplyToAll         bool
	PostID             string
	Position           int
	Via                string
}

func (s *Service) ChangeGroup(ctx context.Context, in GroupChange) (Group, error) {
	if err := requireActor(in.Actor); err != nil {
		return Group{}, err
	}
	if in.Action == "create" || in.Action == "edit" {
		in.Title = singleLine(in.Title)
		in.Description = strings.TrimSpace(in.Description)
		if in.Title == "" {
			return Group{}, invalid("title", "required")
		}
		if err := validateTitle(in.Title); err != nil {
			return Group{}, err
		}
		if err := checkLen("description", in.Description, MaxSummaryRunes); err != nil {
			return Group{}, err
		}
	}
	if in.Action == "create" {
		if in.Kind != Collection && in.Kind != Series {
			return Group{}, invalid("kind", "must be collection or series")
		}
		if in.Visibility == "" {
			in.Visibility = VisibilityPrivate
		}
		in.ID = s.newID()
	} else if in.Version < 1 || in.ID == "" {
		return Group{}, invalid("group", "id and current version required")
	}
	if (in.Action == "create" || in.Action == "access") && !s.settable(in.Visibility) {
		return Group{}, s.invalidVisibility()
	}
	if in.ApplyToAll && in.Action != "access" {
		return Group{}, invalid("apply_to_all", "only valid with access")
	}
	via, err := normalizeVia(in.Via)
	if err != nil {
		return Group{}, err
	}
	in.Via = via
	now := s.clock()
	var out Group
	err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
		if in.Action == "create" {
			if err := requireMember(ctx, tx, s.teams, in.Actor); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO artifact_groups
				(id,team_id,user_id,kind,title,description,visibility,created_at,updated_at)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8)`, in.ID, in.Actor.TeamID, in.Actor.UserID, in.Kind, in.Title, in.Description, in.Visibility, s.db.TimeArg(now))
			if err != nil {
				return fmt.Errorf("posts: create group: %w", err)
			}
			if in.PostID != "" {
				g, add := Group{ID: in.ID, TeamID: in.Actor.TeamID, Kind: in.Kind, Visibility: in.Visibility}, in
				add.Action = "add"
				if err := s.editGroup(ctx, tx, &g, add, now); err != nil {
					return err
				}
			}
		} else {
			g, err := s.loadGroup(ctx, tx, in.Actor, in.ID, "")
			if err != nil {
				return err
			}
			if in.Action == "delete" && !g.CanDelete || in.Action == "access" && !g.CanShare {
				return ErrNotFound
			}
			if g.Version != in.Version {
				return ErrConflict
			}
			if in.Action == "delete" {
				_, err := tx.ExecContext(ctx, `DELETE FROM artifact_groups WHERE team_id=$1 AND id=$2`, g.TeamID, g.ID)
				return err
			}
			if err := s.editGroup(ctx, tx, &g, in, now); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE artifact_groups SET title=$1,description=$2,visibility=$3,
				version=version+1,updated_at=$4 WHERE team_id=$5 AND id=$6`, g.Title, g.Description, g.Visibility, s.db.TimeArg(now), g.TeamID, g.ID)
			if err != nil {
				return fmt.Errorf("posts: update group: %w", err)
			}
		}
		var err error
		out, err = s.loadGroup(ctx, tx, in.Actor, in.ID, "")
		return err
	})
	if err != nil {
		return Group{}, err
	}
	return out, nil
}

func (s *Service) editGroup(ctx context.Context, tx *store.WriteTx, g *Group, in GroupChange, now time.Time) error {
	switch in.Action {
	case "edit":
		g.Title, g.Description = in.Title, in.Description
	case "access":
		if g.Count != len(g.Items) && (in.ApplyToAll || in.Visibility != VisibilityPrivate) {
			return invalid("access", "Remove unavailable artifacts before changing access.")
		}
		for _, p := range g.Items {
			if in.ApplyToAll && p.Visibility != in.Visibility {
				if p.AuthorID != in.Actor.UserID {
					return invalid("access", "Only the author can change this artifact’s access. Ask them to change it or remove the artifact.")
				}
				var err error
				p, err = s.setVisibilityTx(ctx, tx, in.Actor, p.ID, in.Visibility, in.Via, now)
				if err != nil {
					return err
				}
			}
			if err := checkAudience(in.Visibility, p); err != nil {
				return err
			}
		}
		g.Visibility = in.Visibility
	case "add":
		var ar args
		where := append(activeScopeWhere(&ar, in.Actor, ScopeTeam, s.teams, "p"), "p.id = "+ar.add(in.PostID))
		p, err := scanPost(tx.QueryRowContext(ctx, metadataSelect+postFrom+" WHERE "+strings.Join(where, " AND "), ar...))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := checkAudience(g.Visibility, p); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO artifact_group_items (team_id,group_id,kind,post_id,position)
			SELECT team_id,id,kind,$3,CASE WHEN kind='series' THEN
				(SELECT COALESCE(max(position),0)+1 FROM artifact_group_items WHERE group_id=$2) END
			FROM artifact_groups WHERE team_id=$1 AND id=$2`, g.TeamID, g.ID, p.ID)
		if store.IsUniqueViolation(err) {
			if g.Kind == Series {
				return invalid("artifact", "Already in a series. Remove it from that series first.")
			}
			return invalid("artifact", "Already in this collection.")
		}
		return err
	case "remove", "move":
		from := slices.IndexFunc(g.Items, func(p Post) bool { return p.ID == in.PostID })
		if from < 0 {
			return ErrNotFound
		}
		if in.Action == "remove" {
			_, err := tx.ExecContext(ctx, `DELETE FROM artifact_group_items WHERE team_id=$1 AND group_id=$2 AND post_id=$3`, g.TeamID, g.ID, in.PostID)
			return err
		}
		if g.Kind != Series || in.Position < 1 || in.Position > len(g.Items) {
			return invalid("position", "Choose a part number in this series.")
		}
		if g.Count != len(g.Items) {
			return invalid("position", "Remove unavailable artifacts before reordering.")
		}
		// Replace only references. This also closes gaps left by post deletion
		// without transiently violating the unique position constraint.
		p := g.Items[from]
		items := slices.Insert(slices.Delete(g.Items, from, from+1), in.Position-1, p)
		if _, err := tx.ExecContext(ctx, `DELETE FROM artifact_group_items WHERE team_id=$1 AND group_id=$2`, g.TeamID, g.ID); err != nil {
			return err
		}
		for i, item := range items {
			if _, err := tx.ExecContext(ctx, `INSERT INTO artifact_group_items (team_id,group_id,kind,post_id,position)
				VALUES ($1,$2,'series',$3,$4)`, g.TeamID, g.ID, item.ID, i+1); err != nil {
				return err
			}
		}
	case "remove_unavailable":
		var ar args
		where := activeScopeWhere(&ar, in.Actor, ScopeTeam, s.teams, "p")
		query := `DELETE FROM artifact_group_items WHERE team_id=` + ar.add(g.TeamID) + ` AND group_id=` + ar.add(g.ID) + `
			AND NOT EXISTS (SELECT 1 FROM posts p WHERE p.id=artifact_group_items.post_id AND ` + strings.Join(where, " AND ") + `)`
		_, err := tx.ExecContext(ctx, query, ar...)
		return err
	default:
		return invalid("action", "must be create, edit, add, remove, move, access, remove_unavailable or delete")
	}
	return nil
}

func checkAudience(v Visibility, p Post) error {
	if v == VisibilityPrivate {
		return nil
	}
	if !p.IsPublished() {
		return invalid("status", "Publish drafts or remove them before sharing.")
	}
	if v == VisibilityLink && !p.IsLink() {
		return invalid("access", "Set every artifact to Unlisted or remove it before sharing this link.")
	}
	if v == VisibilityTeam && !(p.IsTeam() || p.IsLink()) {
		return invalid("access", "Set private artifacts to Team or Unlisted first.")
	}
	return nil
}
