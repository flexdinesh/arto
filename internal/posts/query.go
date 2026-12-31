package posts

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

const (
	defaultLimit    = 20
	maxFeedLimit    = 50
	maxAdminLimit   = 100
	maxSearchOffset = 500
	maxQueryRunes   = 200
	maxQueryTerms   = 16
)

func feedLimit(n, maxN int) int {
	if n <= 0 {
		return defaultLimit
	}
	return min(n, maxN)
}

// Get returns the actor's own post in its team, any status. Another
// user's post, a post in another team and a team the actor no longer
// belongs to are ErrNotFound.
func (s *Service) Get(ctx context.Context, a Actor, id string) (Post, error) {
	if err := requireActor(a); err != nil {
		return Post{}, err
	}
	return s.getActivePost(ctx, s.db.Read, a, id)
}

// GetReadable returns any post userID may read by the read rule (ADR 0042):
// userID is an enabled member of the post's team and either wrote it or it
// is published with visibility team or link (teams off: link, and only in
// the installation team). Post.TeamID names the post's team. Anything else
// is ErrNotFound.
func (s *Service) GetReadable(ctx context.Context, userID, id string) (Post, error) {
	if userID == "" {
		return Post{}, invalid("user", "required")
	}
	return s.getReadable(ctx, s.db.Read, userID, id)
}

func (s *Service) getReadable(ctx context.Context, q querier, userID, id string) (Post, error) {
	query := postSelect + `, p.artifact_html` + postFrom + ` WHERE p.id = $1 AND ` + activeFormat("p") + ` AND ` + s.memberPost("$2")
	var source string
	p, err := scanPost(q.QueryRowContext(ctx, query, id, userID), &source)
	if errors.Is(err, sql.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	p.ArtifactHTML = source
	return p, err
}

// GetPublic returns any author's post if it is published with visibility
// link and its author is not disabled; anything else is ErrNotFound. It is
// the one read not scoped to a member: it serves post links to anyone,
// whatever the team. Without Options.PublicReads (local mode) it is always
// ErrNotFound.
func (s *Service) GetPublic(ctx context.Context, id string) (Post, error) {
	if !s.publicReads {
		return Post{}, ErrNotFound
	}
	var source string
	p, err := scanPost(s.db.Read.QueryRowContext(ctx, postSelect+`, p.artifact_html`+postFrom+` WHERE p.id = $1 AND `+
		publicPost+` AND `+activeFormat("p"), id), &source)
	if errors.Is(err, sql.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	p.ArtifactHTML = source
	return p, err
}

// A feed cursor is the last post's publish time in Unix microseconds (the
// database's precision) and its id.
func encodeFeedCursor(p Post) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(strconv.FormatInt(p.PublishedAt.UnixMicro(), 10) + ":" + p.ID))
}

func decodeFeedCursor(c string) (time.Time, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err == nil {
		ts, id, ok := strings.Cut(string(b), ":")
		if n, perr := strconv.ParseInt(ts, 10, 64); ok && perr == nil && id != "" && len(id) <= 64 {
			return time.UnixMicro(n).UTC(), id, nil
		}
	}
	return time.Time{}, "", invalid("cursor", "invalid cursor")
}

// Feed returns the published posts in the actor's team under q.Scope,
// newest first, using keyset pagination.
func (s *Service) Feed(ctx context.Context, q FeedQuery) (Page, error) {
	if err := requireActor(q.Actor); err != nil {
		return Page{}, err
	}
	if err := checkScope(q.Scope); err != nil {
		return Page{}, err
	}
	limit := feedLimit(q.Limit, maxFeedLimit)
	var a args
	where := append(archivedWhere(activeScopeWhere(&a, q.Actor, q.Scope, s.teams, "p"), "", "p"), "p.status = 'published'")
	if q.Persona != "" {
		where = append(where, "a.handle = "+a.add(normalizeHandle(q.Persona)))
	}
	if q.Cursor != "" {
		ts, id, err := decodeFeedCursor(q.Cursor)
		if err != nil {
			return Page{}, err
		}
		where = append(where, "(p.published_at, p.id) < ("+a.add(s.db.TimeArg(ts))+", "+a.add(id)+")")
	}
	query := postSelect + postFrom + " WHERE " + strings.Join(where, " AND ") +
		" ORDER BY p.published_at DESC, p.id DESC LIMIT " + a.add(limit+1)
	ps, err := queryPosts(ctx, s.db.Read, query, a...)
	if err != nil {
		return Page{}, err
	}
	page := Page{Posts: ps}
	if len(ps) > limit {
		page.Posts = ps[:limit]
		page.NextCursor = encodeFeedCursor(page.Posts[limit-1])
	}
	return page, nil
}

// Search returns the published posts in the actor's team under q.Scope
// matching q, best match first. The index finds and ranks the matches;
// hydrate applies the read rule again.
func (s *Service) Search(ctx context.Context, q SearchQuery) (SearchPage, error) {
	if err := requireActor(q.Actor); err != nil {
		return SearchPage{}, err
	}
	if err := checkScope(q.Scope); err != nil {
		return SearchPage{}, err
	}
	if err := checkArchived(q.Archived); err != nil {
		return SearchPage{}, err
	}
	limit := feedLimit(q.Limit, maxFeedLimit)
	offset := 0
	if q.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		n, perr := strconv.Atoi(string(b))
		if err != nil || perr != nil || n < 0 || n > maxSearchOffset {
			return SearchPage{}, invalid("cursor", "invalid cursor")
		}
		offset = n
	}
	text := searchText(q.Q)
	if !hasTerm(text) || offset >= maxSearchOffset {
		return SearchPage{}, nil
	}
	limit = min(limit, maxSearchOffset-offset)
	found, err := s.index.Search(ctx, IndexQuery{Actor: q.Actor, Scope: q.Scope, Teams: s.teams, Text: text,
		Status: StatusPublished, Archived: q.Archived, Limit: limit + 1, Offset: offset, Snippets: true})
	if err != nil {
		return SearchPage{}, err
	}
	more := len(found) > limit
	if more {
		found = found[:limit]
	}
	hits, err := s.hydrate(ctx, q.Actor, q.Scope, found)
	if err != nil {
		return SearchPage{}, err
	}
	page := SearchPage{Hits: hits}
	if more {
		if next := offset + limit; next < maxSearchOffset {
			page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(next)))
		}
	}
	return page, nil
}

var adminSorts = map[string]string{
	"":          "p.updated_at DESC, p.id DESC",
	"updated":   "p.updated_at DESC, p.id DESC",
	"created":   "p.created_at DESC, p.id DESC",
	"published": "p.published_at IS NULL, p.published_at DESC, p.id DESC",
	"title":     "lower(p.title) ASC, p.id ASC",
}

// AdminList lists the posts in the actor's team under q.Scope, any status
// the actor may read, with filters, sorting and a total count. Q is a
// full-text filter: the index finds every match, then one scoped query
// filters, sorts, counts and pages them.
// ListMetadata returns the same authorized page as AdminList with bounded
// display metadata and without the bodies used by existing web callers.
func (s *Service) ListMetadata(ctx context.Context, q AdminQuery) (AdminPage, error) {
	return s.adminList(ctx, q, metadataSelect)
}

func (s *Service) AdminList(ctx context.Context, q AdminQuery) (AdminPage, error) {
	return s.adminList(ctx, q, postSelect)
}

func (s *Service) adminList(ctx context.Context, q AdminQuery, projection string) (AdminPage, error) {
	if err := requireActor(q.Actor); err != nil {
		return AdminPage{}, err
	}
	if err := checkScope(q.Scope); err != nil {
		return AdminPage{}, err
	}
	if err := checkArchived(q.Archived); err != nil {
		return AdminPage{}, err
	}
	order, ok := adminSorts[q.Sort]
	if !ok {
		return AdminPage{}, invalid("sort", "must be one of updated, created, published, title")
	}
	if q.Offset < 0 {
		return AdminPage{}, invalid("offset", "must not be negative")
	}
	limit := feedLimit(q.Limit, maxAdminLimit)
	var a args
	where := archivedWhere(activeScopeWhere(&a, q.Actor, q.Scope, s.teams, "p"), q.Archived, "p")
	switch Status(q.Status) {
	case "":
	case StatusDraft, StatusPublished:
		where = append(where, "p.status = "+a.add(q.Status))
	default:
		return AdminPage{}, invalid("status", "must be draft or published")
	}
	switch v := Visibility(q.Visibility); {
	case v == "":
	case !slices.Contains(s.Visibilities(), v):
		return AdminPage{}, invalid("visibility", VisibilityMessage(s.Visibilities()))
	case v == VisibilityPrivate && !s.teams:
		// Teams off: a team post reads as private to its author.
		where = append(where, "p.visibility IN ("+a.add(string(VisibilityPrivate))+", "+a.add(string(VisibilityTeam))+")")
	default:
		where = append(where, "p.visibility = "+a.add(string(v)))
	}
	if q.Format != "" {
		if len(q.Formats) > 0 {
			return AdminPage{}, invalid("format", "specify either format or formats")
		}
		q.Formats = []Format{Format(q.Format)}
	}
	var formats []Format
	for _, format := range q.Formats {
		if !format.valid() {
			return AdminPage{}, invalid("format", formatMessage)
		}
		if !slices.Contains(formats, format) {
			formats = append(formats, format)
		}
	}
	if len(formats) > 0 {
		where = append(where, formatFilter(&a, "p", formats))
	}
	if q.Persona != "" {
		where = append(where, "a.handle = "+a.add(normalizeHandle(q.Persona)))
	}
	// Text without a term filters nothing. Otherwise the index finds every
	// match and the query below applies the remaining filters, sort, count
	// and page to that set.
	if text := searchText(q.Q); hasTerm(text) {
		found, err := s.index.Search(ctx, IndexQuery{Actor: q.Actor, Scope: q.Scope, Teams: s.teams, Text: text,
			Status: Status(q.Status), Formats: formats, Persona: normalizeHandle(q.Persona), Archived: q.Archived})
		if err != nil {
			return AdminPage{}, err
		}
		if len(found) == 0 {
			return AdminPage{}, nil
		}
		where = append(where, "p.seq IN ("+s.db.Int64Set(a.add(store.Int64SetArg(hitSeqs(found))))+")")
	}
	return s.listPage(ctx, projection, a, where, order, limit, q.Offset)
}

// listPage counts the posts matching where (its arguments in a) and
// returns one page of them.
func (s *Service) listPage(ctx context.Context, projection string, a args, where []string, order string, limit, offset int) (AdminPage, error) {
	cond := " WHERE " + strings.Join(where, " AND ")
	var page AdminPage
	if err := s.db.Read.QueryRowContext(ctx, "SELECT count(*)"+postFrom+cond, a...).Scan(&page.Total); err != nil {
		return AdminPage{}, fmt.Errorf("posts: admin count: %w", err)
	}
	query := projection + postFrom + cond + " ORDER BY " + order + " LIMIT " + a.add(limit) + " OFFSET " + a.add(offset)
	ps, err := queryPosts(ctx, s.db.Read, query, a...)
	if err != nil {
		return AdminPage{}, err
	}
	page.Posts = ps
	return page, nil
}

// UsingMedia lists the artifacts in the actor's team the actor may read
// whose current version names the uploaded image at path (its /media/ path)
// in the body, HTML or cover, most recently updated first, with their total.
// Bodies are scanned: nothing records which artifact embeds which image.
func (s *Service) UsingMedia(ctx context.Context, actor Actor, path string, limit int) (AdminPage, error) {
	if err := requireActor(actor); err != nil {
		return AdminPage{}, err
	}
	if !mediaPathRe.MatchString(path) || strings.Contains(path, "_") {
		return AdminPage{}, invalid("path", "must be an uploaded image's /media/ path")
	}
	var a args
	where := activeScopeWhere(&a, actor, ScopeTeam, s.teams, "p")
	// The checked path has no LIKE wildcards (% or _).
	like := " LIKE " + a.add("%"+path+"%")
	where = append(where, "(p.body_markdown"+like+" OR p.artifact_html"+like+" OR p.cover_image_url"+like+")")
	return s.listPage(ctx, metadataSelect, a, where, adminSorts["updated"], feedLimit(limit, maxAdminLimit), 0)
}

// Revisions returns the revisions of the actor's own post, newest first.
func (s *Service) Revisions(ctx context.Context, a Actor, id string) ([]Revision, error) {
	if err := requireActor(a); err != nil {
		return nil, err
	}
	if _, err := s.postSeq(ctx, s.db.Read, a, id); err != nil {
		return nil, err
	}
	rows, err := s.db.Read.QueryContext(ctx, revisionSelect+revisionFrom+` WHERE r.post_id = $1 AND p.user_id = $2 ORDER BY r.version DESC`, id, a.UserID)
	if err != nil {
		return nil, fmt.Errorf("posts: query revisions: %w", err)
	}
	defer rows.Close()
	var out []Revision
	for rows.Next() {
		r, err := scanRevision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("posts: revision rows: %w", err)
	}
	return out, nil
}

// Revision returns one revision of the actor's own post.
func (s *Service) Revision(ctx context.Context, a Actor, id string, version int) (Revision, error) {
	if err := requireActor(a); err != nil {
		return Revision{}, err
	}
	if _, err := s.postSeq(ctx, s.db.Read, a, id); err != nil {
		return Revision{}, err
	}
	var source string
	r, err := scanRevision(s.db.Read.QueryRowContext(ctx,
		revisionSelect+`, r.artifact_html`+revisionFrom+` WHERE r.post_id = $1 AND r.version = $2 AND p.user_id = $3`, id, version, a.UserID), &source)
	if errors.Is(err, sql.ErrNoRows) {
		return Revision{}, ErrNotFound
	}
	r.ArtifactHTML = source
	return r, err
}

const revisionSelect = `SELECT r.post_id, r.version, r.title, r.summary, r.body_markdown, r.status,
	r.visibility, r.format, r.edit_note, r.via, r.created_at,
	COALESCE(r.audience_team_id, ''), COALESCE(r.audience_team_name, ''),
	COALESCE(r.slug, ''), COALESCE(r.cover_image_url, ''), COALESCE(r.canonical_url, ''), r.slug IS NOT NULL, r.alt_text`

const revisionFrom = ` FROM post_revisions r JOIN posts p ON p.id = r.post_id`

func scanRevision(s scanner, extra ...any) (Revision, error) {
	var (
		r                  Revision
		status, visibility string
		format             string
	)
	dest := []any{&r.PostID, &r.Version, &r.Title, &r.Summary, &r.BodyMarkdown, &status, &visibility,
		&format, &r.EditNote, &r.Via, store.ScanTime(&r.CreatedAt), &r.TeamID, &r.TeamName,
		&r.Slug, &r.CoverImageURL, &r.CanonicalURL, &r.MetadataRecorded, &r.AltText}
	err := s.Scan(append(dest, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Revision{}, err
	}
	if err != nil {
		return Revision{}, fmt.Errorf("posts: scan revision: %w", err)
	}
	r.Status = Status(status)
	r.Visibility = Visibility(visibility)
	r.Format = Format(format)
	return r, nil
}

// Stats returns the counts of the posts in the actor's team under scope.
func (s *Service) Stats(ctx context.Context, a Actor, sc Scope) (Stats, error) {
	if err := requireActor(a); err != nil {
		return Stats{}, err
	}
	if err := checkScope(sc); err != nil {
		return Stats{}, err
	}
	var ar args
	personas := ar.add(a.UserID)
	where := archivedWhere(activeScopeWhere(&ar, a, sc, s.teams, "p"), "", "p")
	groups := s.groupScope(&ar, a, sc)
	var st Stats
	err := s.db.Read.QueryRowContext(ctx, `
		SELECT count(*),
			count(*) FILTER (WHERE p.status = 'published'),
			count(*) FILTER (WHERE p.status = 'draft'),
			count(*) FILTER (WHERE p.visibility = 'link'),
			count(*) FILTER (WHERE p.visibility = 'private'),
			count(*) FILTER (WHERE p.format = 'page'),
			count(*) FILTER (WHERE p.format = 'slides'),
			count(*) FILTER (WHERE p.format = 'html'),
			count(*) FILTER (WHERE p.format = 'design'),
			count(*) FILTER (WHERE p.format = 'markdown'),
			count(*) FILTER (WHERE p.format = 'mermaid'),
			count(*) FILTER (WHERE p.format = 'txt'),
			count(*) FILTER (WHERE p.format = 'log'),
			count(*) FILTER (WHERE p.format = 'json'),
			count(*) FILTER (WHERE p.format = 'csv'),
			count(*) FILTER (WHERE p.format = 'image'),
			max(p.created_at),
			(SELECT count(*) FROM personas WHERE user_id = `+personas+`),
			(SELECT count(*) FROM artifact_groups g WHERE g.kind='collection' AND `+groups+`),
			(SELECT count(*) FROM artifact_groups g WHERE g.kind='series' AND `+groups+`)
		FROM posts p WHERE `+strings.Join(where, " AND "), ar...).Scan(&st.Posts, &st.Published, &st.Drafts,
		&st.Link, &st.Private, &st.Pages, &st.Slides, &st.HTML, &st.Design, &st.Markdown, &st.Mermaid, &st.TXT, &st.Log, &st.JSON, &st.CSV, &st.Image, store.ScanTime(&st.LastPostAt), &st.Personas, &st.Collections, &st.Series)
	if err != nil {
		return Stats{}, fmt.Errorf("posts: stats: %w", err)
	}
	return st, nil
}
