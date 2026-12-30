package agentops

import (
	"context"
	"errors"

	"github.com/flexdinesh/arto/internal/posts"
)

type ListGroupsInput struct {
	Kind   string `json:"kind,omitempty" jsonschema:"collection or series; omit for both"`
	Scope  string `json:"scope,omitempty" jsonschema:"mine for only your own groups; omit for all readable groups"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type GetGroupInput struct {
	ID string `json:"id"`
}

type ChangeGroupInput struct {
	Action          string `json:"action" jsonschema:"create, edit, add, remove, move, access, remove_unavailable or delete"`
	ID              string `json:"id,omitempty" jsonschema:"Group ID except on create"`
	ExpectedVersion int    `json:"expected_version,omitempty" jsonschema:"Current group version except on create"`
	Kind            string `json:"kind,omitempty" jsonschema:"On create: collection or series"`
	Title           string `json:"title,omitempty" jsonschema:"Required on create and edit"`
	Description     string `json:"description,omitempty" jsonschema:"Replaced on edit"`
	ArtifactID      string `json:"artifact_id,omitempty" jsonschema:"For add, remove or move"`
	Position        int    `json:"position,omitempty" jsonschema:"For move: destination part number starting at 1"`
	Visibility      string `json:"visibility,omitempty" jsonschema:"On create (defaults to private) or access"`
	ApplyToAll      bool   `json:"apply_to_all,omitempty" jsonschema:"Only for access: change every artifact everywhere, atomically"`
}

type GroupSummary struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Visibility  string `json:"visibility"`
	Version     int    `json:"version"`
	Count       int    `json:"count"`
	Mine        bool   `json:"mine"`
}

type GroupItem struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Format     string `json:"format"`
	Status     string `json:"status"`
	Visibility string `json:"visibility"`
	Mine       bool   `json:"mine"`
}

type GroupResult struct {
	GroupSummary
	Items   []GroupItem `json:"items,omitempty"`
	Deleted bool        `json:"deleted,omitempty"`
}

type ListGroupsResult struct {
	Items []GroupSummary `json:"items"`
	Total int            `json:"total"`
}

func (s *Service) groupSummary(c Caller, g posts.Group) GroupSummary {
	v := g.Visibility
	if v == posts.VisibilityTeam && !s.TeamsEnabled() {
		v = posts.VisibilityPrivate
	}
	return GroupSummary{ID: g.ID, Kind: string(g.Kind), Title: g.Title, Description: g.Description,
		URL: s.links.SiteURL(g.Path()), Visibility: string(v), Version: g.Version, Count: g.Count, Mine: g.CreatorID == c.UserID}
}

func (s *Service) ListGroups(ctx context.Context, c Caller, in ListGroupsInput) (ListGroupsResult, error) {
	if c.missing() {
		return ListGroupsResult{}, ErrMissingOwner
	}
	if in.Scope == "" {
		in.Scope = string(posts.ScopeTeam)
	}
	groups, n, err := s.posts.ListGroups(ctx, posts.GroupQuery{Actor: c.actor(), Kind: posts.GroupKind(in.Kind), Scope: posts.Scope(in.Scope), Offset: in.Offset, Limit: in.Limit})
	if err != nil {
		return ListGroupsResult{}, s.fail(ctx, "list_groups", err)
	}
	out := ListGroupsResult{Items: make([]GroupSummary, 0, len(groups)), Total: n}
	for _, g := range groups {
		out.Items = append(out.Items, s.groupSummary(c, g))
	}
	return out, nil
}

func (s *Service) GetGroup(ctx context.Context, c Caller, in GetGroupInput) (GroupResult, error) {
	if c.missing() {
		return GroupResult{}, ErrMissingOwner
	}
	g, err := s.posts.Group(ctx, c.actor(), in.ID, "")
	if err != nil {
		return GroupResult{}, s.groupError(ctx, "get_group", err)
	}
	return s.groupResult(c, g), nil
}

func (s *Service) ChangeGroup(ctx context.Context, c Caller, in ChangeGroupInput) (GroupResult, error) {
	if c.missing() {
		return GroupResult{}, ErrMissingOwner
	}
	if in.Action == "create" {
		in.ArtifactID = "" // the tool adds artifacts with their own change
	}
	g, err := s.posts.ChangeGroup(ctx, posts.GroupChange{Actor: c.actor(), Via: c.Via, Action: in.Action, ID: in.ID, Version: in.ExpectedVersion,
		Kind: posts.GroupKind(in.Kind), Title: in.Title, Description: in.Description, PostID: in.ArtifactID, Position: in.Position,
		Visibility: posts.Visibility(in.Visibility), ApplyToAll: in.ApplyToAll})
	if err != nil {
		return GroupResult{}, s.groupError(ctx, "change_group", err)
	}
	if in.Action == "delete" {
		return GroupResult{GroupSummary: GroupSummary{ID: in.ID}, Deleted: true}, nil
	}
	return s.groupResult(c, g), nil
}

func (s *Service) groupResult(c Caller, g posts.Group) GroupResult {
	out := GroupResult{GroupSummary: s.groupSummary(c, g)}
	for _, p := range g.Items {
		out.Items = append(out.Items, GroupItem{ID: p.ID, Title: p.DisplayTitle(), Status: string(p.Status), Format: string(p.Format), Visibility: s.visibilityOut(p), Mine: p.AuthorID == c.UserID})
	}
	return out
}

func (s *Service) groupError(ctx context.Context, tool string, err error) error {
	switch {
	case errors.Is(err, posts.ErrConflict):
		return errors.New("group version conflict: call get_group and reapply your change")
	case errors.Is(err, posts.ErrNotFound):
		return errors.New("group or artifact not found for this operation; check list_groups and list_artifacts")
	default:
		return s.fail(ctx, tool, err)
	}
}
