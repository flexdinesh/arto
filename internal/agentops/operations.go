// Package agentops implements the authoring operations shared by agent transports.
package agentops

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
)

// Caller is established by the transport from trusted identity and source
// information: the user acting in one team. Never decode it from an
// operation's arguments.
type Caller struct {
	UserID string
	// TeamID is the token's connection team (hosted) or the local team.
	TeamID string
	Via    string // Revision source, such as cli, stdio or oauth:<connection ID>.
}

func (c Caller) actor() posts.Actor { return posts.Actor{UserID: c.UserID, TeamID: c.TeamID} }

func (c Caller) media() media.Owner { return media.Owner{TeamID: c.TeamID, UserID: c.UserID} }

// missing reports a caller without a user or a team.
func (c Caller) missing() bool {
	return strings.TrimSpace(c.UserID) == "" || strings.TrimSpace(c.TeamID) == ""
}

// ErrMissingOwner is returned by caller-scoped operations without a user or
// a team.
var ErrMissingOwner = errors.New("invalid owner: required")

// Options supplies the domain services and the link policy for this mode.
// Posts, Media and Links are required.
type Options struct {
	Posts           *posts.Service
	Media           *media.Service
	Links           Links
	SiteDescription string
	Local           bool
	// TeamOf names a caller's team while teams are on (hosted, [teams]
	// enabled): reads then cover teammates' published team and link
	// artifacts, a team post reads as team and list_personas names the
	// team. Nil (always in local mode) is teams off: own artifacts only and
	// a team post reads as private.
	TeamOf func(ctx context.Context, userID, teamID string) (TeamRef, error)
	Logger *slog.Logger
}

type Service struct {
	posts  *posts.Service
	media  *media.Service
	links  Links
	teamOf func(ctx context.Context, userID, teamID string) (TeamRef, error)
	log    *slog.Logger
	guide  string
}

func New(opts Options) *Service {
	if opts.Posts == nil || opts.Media == nil || opts.Links == nil {
		panic("agentops: Posts, Media and Links are required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Local {
		// The local library is single-owner and single-team.
		opts.TeamOf = nil
	}
	return &Service{
		posts:  opts.Posts,
		media:  opts.Media,
		links:  opts.Links,
		teamOf: opts.TeamOf,
		log:    opts.Logger,
		guide:  postingGuide(opts.SiteDescription, opts.Local, opts.TeamOf != nil),
	}
}

func (s *Service) MaxImageBytes() int64 { return s.media.MaxBytes() }

// TeamsEnabled reports whether reads cover the caller's team and team
// visibility applies.
func (s *Service) TeamsEnabled() bool { return s.teamOf != nil }

// visibilityOut projects a post's visibility onto results: teams off, a
// team post reads as private.
func (s *Service) visibilityOut(p posts.Post) string {
	if p.IsTeam() && !s.TeamsEnabled() {
		return string(posts.VisibilityPrivate)
	}
	return string(p.Visibility)
}

// ScopeFilterMessage is the list_artifacts scope message.
const ScopeFilterMessage = "must be mine or team"

func ptr[T any](v T) *T { return &v }

func (s *Service) CheckPost(ctx context.Context, caller Caller, in CheckPostInput) (CheckPostResult, error) {
	if caller.missing() {
		return CheckPostResult{}, ErrMissingOwner
	}
	if posts.Format(in.Format).IsReadableFile() || in.File != nil {
		return s.checkFile(ctx, caller, in)
	}
	out, err := s.posts.Check(ctx, caller.UserID, posts.CheckInput{
		Format:        posts.Format(in.Format),
		Title:         in.Title,
		Filename:      in.Filename,
		Summary:       in.Summary,
		CoverImageURL: in.CoverImageURL,
		CanonicalURL:  in.CanonicalURL,
		AltText:       in.AltText,
		BodyMarkdown:  in.BodyMarkdown,
		ArtifactHTML:  in.ArtifactHTML,
	})
	if err != nil {
		return CheckPostResult{}, s.fail(ctx, "check_artifact", err)
	}
	return CheckPostResult{
		Valid: out.Valid, Title: out.Title, Errors: out.Errors, Warnings: out.Warnings,
		Headings: out.Headings, WordCount: out.WordCount, Slides: out.Slides, FindingCount: out.FindingCount,
		Validation: out.Validation,
	}, nil
}

func (s *Service) CreatePost(ctx context.Context, caller Caller, in CreatePostInput) (PostSummary, error) {
	if caller.missing() {
		return PostSummary{}, ErrMissingOwner
	}
	if posts.Format(in.Format).IsReadableFile() || in.File != nil {
		return s.createFile(ctx, caller, in)
	}
	p, err := s.posts.Create(ctx, posts.CreateInput{
		Actor:         caller.actor(),
		Persona:       in.Persona,
		Title:         in.Title,
		Filename:      in.Filename,
		Summary:       in.Summary,
		BodyMarkdown:  in.BodyMarkdown,
		ArtifactHTML:  in.ArtifactHTML,
		Slug:          in.Slug,
		CoverImageURL: in.CoverImageURL,
		CanonicalURL:  in.CanonicalURL,
		AltText:       in.AltText,
		Status:        posts.Status(in.Status),
		Visibility:    posts.Visibility(in.Visibility),
		Format:        posts.Format(in.Format),
		Via:           caller.Via,
	})
	if err != nil {
		return PostSummary{}, s.fail(ctx, "create_artifact", err)
	}
	s.log.InfoContext(ctx, "mcp: artifact created", "id", p.ID, "persona", p.Persona.Handle, "status", p.Status,
		"visibility", p.Visibility, "via", caller.Via)
	return s.summary(caller, p), nil
}

func (s *Service) UpdatePost(ctx context.Context, caller Caller, in UpdatePostInput) (PostSummary, error) {
	if caller.missing() {
		return PostSummary{}, ErrMissingOwner
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return PostSummary{}, errors.New("invalid id: required. Use list_artifacts to find the artifact ID")
	}
	if in.File != nil || (in.Format != nil && posts.Format(*in.Format).IsReadableFile()) {
		in.ID = id
		return s.updateFile(ctx, caller, in)
	}
	var status *posts.Status
	if in.Status != nil {
		status = ptr(posts.Status(*in.Status))
	}
	var visibility *posts.Visibility
	if in.Visibility != nil {
		visibility = ptr(posts.Visibility(*in.Visibility))
	}
	var format *posts.Format
	if in.Format != nil {
		format = ptr(posts.Format(*in.Format))
	}
	p, err := s.posts.Update(ctx, posts.UpdateInput{
		Actor:           caller.actor(),
		ID:              id,
		ExpectedVersion: in.ExpectedVersion,
		Persona:         in.Persona,
		Title:           in.Title,
		Summary:         in.Summary,
		BodyMarkdown:    in.BodyMarkdown,
		ArtifactHTML:    in.ArtifactHTML,
		Slug:            in.Slug,
		CoverImageURL:   in.CoverImageURL,
		CanonicalURL:    in.CanonicalURL,
		AltText:         in.AltText,
		Status:          status,
		Visibility:      visibility,
		Format:          format,
		EditNote:        in.EditNote,
		Via:             caller.Via,
	})
	if errors.Is(err, posts.ErrConflict) {
		return PostSummary{}, s.conflict(ctx, caller.actor(), id, in.ExpectedVersion)
	}
	if errors.Is(err, posts.ErrNotFound) {
		return PostSummary{}, s.notOwn(ctx, caller, id)
	}
	if err != nil {
		return PostSummary{}, s.fail(ctx, "update_artifact", err)
	}
	s.log.InfoContext(ctx, "mcp: artifact updated", "id", p.ID, "version", p.Version, "via", caller.Via)
	return s.summary(caller, p), nil
}

// notOwn explains a failed update: a teammate's artifact the caller can
// read in its team names its author; anything else is not found.
func (s *Service) notOwn(ctx context.Context, caller Caller, id string) error {
	if s.TeamsEnabled() {
		if p, err := s.posts.GetReadable(ctx, caller.UserID, id); err == nil && p.TeamID == caller.TeamID && p.AuthorID != caller.UserID {
			return fmt.Errorf("artifact %q was written by %s; only its author can change it. Create a new artifact instead", id, p.AuthorName)
		}
	}
	return notFound(id)
}

func (s *Service) conflict(ctx context.Context, actor posts.Actor, id string, expected int) error {
	msg := fmt.Sprintf("version conflict: artifact %s was changed by someone else after version %d, so your update was not applied.", id, expected)
	if cur, err := s.posts.Get(ctx, actor, id); err == nil {
		msg += fmt.Sprintf(" It is now at version %d.", cur.Version)
	}
	return errors.New(msg + " Call get_artifact to read the latest body, re-apply your change on top of it, then retry update_artifact with expected_version set to the new version.")
}

func (s *Service) metadata(caller Caller, p posts.Post) (ArtifactMetadata, string) {
	url, adminURL := s.links.PostLinks(p)
	return ArtifactMetadata{Metadata: p.Metadata(caller.UserID, s.visibilityOut(p)), URL: url}, adminURL
}

func (s *Service) summary(caller Caller, p posts.Post) PostSummary {
	meta, adminURL := s.metadata(caller, p)
	if p.File != nil {
		p.Validation = fileMetadataValidation(meta.Metadata)
	}
	return PostSummary{
		ArtifactMetadata: meta, AdminURL: adminURL,
		Warnings: p.Findings, WarningCount: p.FindingCount, Validation: p.Validation,
	}
}

func (s *Service) GetPost(ctx context.Context, caller Caller, in GetPostInput) (PostResult, error) {
	if caller.missing() {
		return PostResult{}, ErrMissingOwner
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return PostResult{}, errors.New("invalid id: required. Use list_artifacts to find the artifact ID")
	}
	p, err := s.readable(ctx, caller, id)
	if errors.Is(err, posts.ErrNotFound) {
		return PostResult{}, notFound(id)
	}
	if err != nil {
		return PostResult{}, s.fail(ctx, "get_artifact", err)
	}
	meta, adminURL := s.metadata(caller, p)
	return PostResult{
		ArtifactMetadata: meta, AdminURL: adminURL,
		BodyMarkdown: p.BodyMarkdown, ArtifactHTML: p.ArtifactHTML, Screens: p.Screens(),
	}, nil
}

// readable returns a post the caller reads in its team: with teams on, its
// own or a teammate's published team or link post (never one of another
// team, even the caller's own); off, only its own.
func (s *Service) readable(ctx context.Context, caller Caller, id string) (posts.Post, error) {
	if !s.TeamsEnabled() {
		return s.posts.Get(ctx, caller.actor(), id)
	}
	p, err := s.posts.GetReadable(ctx, caller.UserID, id)
	if err != nil {
		return posts.Post{}, err
	}
	if p.TeamID != caller.TeamID {
		return posts.Post{}, posts.ErrNotFound
	}
	return p, nil
}

// ArchivePost archives or restores one of the caller's own artifacts. A team
// admin may archive a teammate's artifact in the app, but agents change only
// their user's artifacts.
func (s *Service) ArchivePost(ctx context.Context, caller Caller, in ArchivePostInput) (ArchivePostResult, error) {
	if caller.missing() {
		return ArchivePostResult{}, ErrMissingOwner
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return ArchivePostResult{}, errors.New("invalid id: required. Use list_artifacts to find the artifact ID")
	}
	p, err := s.posts.Get(ctx, caller.actor(), id)
	if err == nil {
		p, err = s.posts.SetArchived(ctx, caller.actor(), id, in.Archived)
	}
	if errors.Is(err, posts.ErrNotFound) {
		return ArchivePostResult{}, s.notOwn(ctx, caller, id)
	}
	if err != nil {
		return ArchivePostResult{}, s.fail(ctx, "archive_artifact", err)
	}
	s.log.InfoContext(ctx, "mcp: artifact archived", "id", p.ID, "archived", in.Archived, "via", caller.Via)
	meta, adminURL := s.metadata(caller, p)
	return ArchivePostResult{ArtifactMetadata: meta, AdminURL: adminURL}, nil
}

// VisibilityFilterMessage is the list_artifacts filter message: the
// service's visibilities plus all, e.g. "must be private, link or all".
func VisibilityFilterMessage(allowed []posts.Visibility) string {
	names := make([]string, 0, len(allowed))
	for _, v := range allowed {
		names = append(names, string(v))
	}
	return "must be " + strings.Join(names, ", ") + " or all"
}

func (s *Service) ListPosts(ctx context.Context, caller Caller, in ListPostsInput) (ListPostsResult, error) {
	if caller.missing() {
		return ListPostsResult{}, ErrMissingOwner
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "all" {
		status = ""
	}
	visibility := strings.ToLower(strings.TrimSpace(in.Visibility))
	if visibility == "all" {
		visibility = ""
	}
	var archived posts.Archived
	switch v := strings.ToLower(strings.TrimSpace(in.Archived)); v {
	case "", "exclude":
	case "include", "only":
		archived = posts.Archived(v)
	default:
		return ListPostsResult{}, errors.New("invalid archived: must be exclude, include or only")
	}
	var scope posts.Scope
	switch strings.ToLower(strings.TrimSpace(in.Scope)) {
	case "", "team":
		scope = posts.ScopeTeam
	case "mine":
		scope = posts.ScopeMine
	default:
		return ListPostsResult{}, errors.New("invalid scope: " + ScopeFilterMessage)
	}
	// Personas belong to one user; teams off reads own artifacts only.
	if !s.TeamsEnabled() || strings.TrimSpace(in.Persona) != "" {
		scope = posts.ScopeMine
	}
	page, err := s.posts.ListMetadata(ctx, posts.AdminQuery{
		Actor:      caller.actor(),
		Scope:      scope,
		Q:          in.Query,
		Format:     in.Format,
		Status:     status,
		Visibility: visibility,
		Persona:    in.Persona,
		Archived:   archived,
		Offset:     in.Offset,
		Limit:      in.Limit,
	})
	if err != nil {
		var ve *posts.ValidationError
		if errors.As(err, &ve) && ve.Field == "status" {
			return ListPostsResult{}, errors.New("invalid status: must be draft, published or all")
		}
		if errors.As(err, &ve) && ve.Field == "visibility" {
			return ListPostsResult{}, errors.New("invalid visibility: " + VisibilityFilterMessage(s.posts.Visibilities()))
		}
		return ListPostsResult{}, s.fail(ctx, "list_artifacts", err)
	}
	out := ListPostsResult{Items: make([]ListItem, 0, len(page.Posts)), Total: page.Total, Offset: in.Offset}
	for _, p := range page.Posts {
		meta, _ := s.metadata(caller, p)
		out.Items = append(out.Items, ListItem{ArtifactMetadata: meta})
	}
	if next := in.Offset + len(page.Posts); len(page.Posts) > 0 && next < page.Total {
		out.NextOffset = next
	}
	return out, nil
}

func (s *Service) ListPersonas(ctx context.Context, caller Caller) (ListPersonasResult, error) {
	if caller.missing() {
		return ListPersonasResult{}, ErrMissingOwner
	}
	ps, err := s.posts.Personas(ctx, caller.UserID, false)
	if err != nil {
		return ListPersonasResult{}, s.fail(ctx, "list_personas", err)
	}
	out := ListPersonasResult{Personas: make([]Persona, 0, len(ps))}
	for _, p := range ps {
		out.Personas = append(out.Personas, Persona{Handle: p.Handle, Name: p.Name, Brief: p.Brief, PostCount: p.PostCount})
	}
	if s.teamOf != nil {
		ref, err := s.teamOf(ctx, caller.UserID, caller.TeamID)
		if err != nil {
			return ListPersonasResult{}, s.fail(ctx, "list_personas", err)
		}
		out.Team = &ref
	}
	return out, nil
}

func (s *Service) UploadImage(ctx context.Context, caller Caller, in UploadImageInput) (UploadImageResult, error) {
	if caller.missing() {
		return UploadImageResult{}, ErrMissingOwner
	}
	label := "image"
	if name := strings.TrimSpace(in.Filename); name != "" {
		label = fmt.Sprintf("image %q", name)
	}
	data, err := decodeImage(in.DataBase64, s.media.MaxBytes())
	if err != nil {
		return UploadImageResult{}, fmt.Errorf("invalid %s: %w", label, err)
	}
	img, already, err := s.media.Upload(ctx, caller.media(), media.UploadInput{Data: data, Alt: in.Alt, Filename: in.Filename})
	switch ve, ok := errors.AsType[*media.ValidationError](err); {
	case ok && ve.Field == "alt":
		return UploadImageResult{}, fmt.Errorf("invalid alt: %s. Describe what the image shows (e.g. \"Latency histogram: p99 drops from 80ms to 12ms\")", ve.Message)
	case ok && ve.Field == "data":
		return UploadImageResult{}, fmt.Errorf("invalid %s: %s", label, ve.Message)
	case err != nil:
		return UploadImageResult{}, s.fail(ctx, "upload_image", err)
	}
	s.log.InfoContext(ctx, "mcp: image uploaded", "id", img.ID, "already", already, "size", img.Size)
	path := img.Path()
	out := UploadImageResult{
		ID:          img.ID,
		URL:         s.links.SiteURL(path),
		Path:        path,
		Markdown:    "![" + escapeAlt(img.Alt) + "](" + path + ")",
		Width:       img.Width,
		Height:      img.Height,
		ContentType: img.ContentType,
		SizeBytes:   img.Size,
		Created:     !already,
	}
	return out, nil
}

// decodeImage decodes raw or data-URI base64, rejecting payloads whose
// encoded length already exceeds maxBytes before decoding.
func decodeImage(s string, maxBytes int64) ([]byte, error) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "data:"); ok {
		meta, payload, found := strings.Cut(rest, ",")
		if !found || !strings.HasSuffix(strings.ToLower(meta), ";base64") {
			return nil, errors.New("data URI must look like data:image/png;base64,<data>")
		}
		s = payload
	}
	limit := base64.StdEncoding.EncodedLen(int(maxBytes))
	tooLarge := fmt.Errorf("image exceeds the %d MiB limit; resize or compress it (e.g. WebP or JPEG, smaller dimensions) and retry", maxBytes>>20)
	// Whitespace (line wrapping) may add a little; anything this long is too large.
	if len(s) > limit+limit/8+64 {
		return nil, tooLarge
	}
	s = strings.Join(strings.Fields(s), "")
	if s == "" {
		return nil, errors.New("data_base64 is empty")
	}
	if len(s) > limit {
		return nil, tooLarge
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if data, err := enc.DecodeString(s); err == nil {
			if int64(len(data)) > maxBytes {
				return nil, tooLarge
			}
			return data, nil
		}
	}
	return nil, errors.New("data_base64 is not valid base64")
}

func escapeAlt(s string) string {
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(s)
}

func notFound(id string) error {
	return fmt.Errorf("artifact %q not found. Check the id; use list_artifacts to find artifacts", id)
}

// fail maps an operation error to an actionable tool error. Unexpected
// errors are logged and hidden from the client.
func (s *Service) fail(ctx context.Context, tool string, err error) error {
	var ve *posts.ValidationError
	switch {
	case errors.As(err, &ve) && ve.Field == "update":
		return errors.New("nothing to update: provide at least one of persona, title, summary, body_markdown, artifact_html, cover_image_url, canonical_url, slug, status, visibility, format or alt_text (images)")
	case errors.As(err, &ve) && ve.Field == "persona":
		// The message lists the valid handles; pass it on verbatim.
		return fmt.Errorf("invalid persona: %s. Call list_personas, pick the persona whose brief fits, and call %s again",
			ve.Message, tool)
	case errors.As(err, &ve) && ve.Field == "body_markdown":
		return fmt.Errorf("invalid body_markdown: %s\nFix this field and call %s again. Use check_artifact to preview validation and get_artifact_guide for the rules",
			ve.Message, tool)
	case errors.As(err, &ve):
		return fmt.Errorf("invalid %s: %s. Fix this field and call %s again (see get_artifact_guide for the rules)",
			ve.Field, ve.Message, tool)
	case errors.Is(err, posts.ErrNotFound):
		return errors.New("artifact not found. Check the id; use list_artifacts to find artifacts")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s was cancelled: %w", tool, err)
	}
	s.log.ErrorContext(ctx, "mcp: tool failed", "tool", tool, "err", err)
	return fmt.Errorf("internal error in %s; retry later or report it to the site operator", tool)
}
