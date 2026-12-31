package posts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const postSelect = `SELECT p.id, p.slug, p.title, p.summary, p.body_markdown, p.body_html, p.body_text,
	p.cover_image_url, p.canonical_url, p.status, p.visibility, p.format, p.version, p.word_count,
	p.created_at, p.updated_at, p.published_at, p.archived_at,
    CASE WHEN p.format IN ('html', 'design') THEN octet_length(p.artifact_html) WHEN p.format = 'json' THEN COALESCE(f.size_bytes, 0) ELSE 0 END,
    CASE WHEN p.format = 'mermaid' THEN ` + mermaidLineCount + ` ELSE COALESCE(f.lines, 0) END,
    CASE WHEN p.format = 'slides' THEN (length(p.body_html) - length(replace(p.body_html, '<section class="slide" ', ''))) / length('<section class="slide" ') ELSE 0 END, p.screen_count,
	a.handle, a.name, a.archived_at IS NOT NULL, a.created_at, a.updated_at, p.user_id, au.display_name, p.team_id,
	COALESCE(f.name, ''), COALESCE(f.size_bytes, 0), COALESCE(f.sha256, ''), f.log_counts, f.json_index, f.csv_stats,
	p.alt_text, COALESCE(f.mime, ''), COALESCE(f.width, 0), COALESCE(f.height, 0), f.image_frames, f.image_animated`

// The SQL formula matches sourceLines on SQLite and Postgres.
const mermaidLinesSource = "rtrim(replace(p.body_markdown, '\r\n', '\n'), '\n')"
const mermaidLineCount = "(CASE WHEN " + mermaidLinesSource + " = '' THEN 0 ELSE 1 + length(" +
	mermaidLinesSource + ") - length(replace(" + mermaidLinesSource + ", '\n', '')) END)"

var metadataSelect = strings.NewReplacer(
	"p.body_markdown, p.body_html, p.body_text,",
	"'', CASE WHEN p.title = '' AND p.summary = '' THEN substr(p.body_html, 1, 8192) ELSE '' END, '',",
).Replace(postSelect)

const postFrom = ` FROM posts p JOIN personas a ON a.id = p.persona_id JOIN users au ON au.id = p.user_id
	LEFT JOIN post_file_sources f ON f.post_id = p.id AND f.format = p.format AND f.id = p.file_source_id`

type scanner interface{ Scan(dest ...any) error }

func scanPost(s scanner, extra ...any) (Post, error) {
	var (
		p                           Post
		status, visibility          string
		format                      string
		file                        FileMetadata
		counts, jsonIndex, csvStats sql.NullString
		imageFrames, imageAnimated  sql.NullInt64
		fileMIME                    string
		fileWidth, fileHeight       int
	)
	dest := []any{
		&p.ID, &p.Slug, &p.Title, &p.Summary, &p.BodyMarkdown, &p.BodyHTML, &p.BodyText,
		&p.CoverImageURL, &p.CanonicalURL, &status, &visibility, &format, &p.Version, &p.WordCount,
		store.ScanTime(&p.CreatedAt), store.ScanTime(&p.UpdatedAt), store.ScanTime(&p.PublishedAt), store.ScanTime(&p.ArchivedAt),
		&p.ArtifactBytes, &p.sourceLineCount, &p.slideCount, &p.screenCount,
		&p.Persona.Handle, &p.Persona.Name, &p.Persona.Archived, store.ScanTime(&p.Persona.CreatedAt), store.ScanTime(&p.Persona.UpdatedAt),
		&p.AuthorID, &p.AuthorName, &p.TeamID,
		&file.Name, &file.SizeBytes, &file.SHA256, &counts, &jsonIndex, &csvStats,
		&p.AltText, &fileMIME, &fileWidth, &fileHeight, &imageFrames, &imageAnimated,
	}
	if err := s.Scan(append(dest, extra...)...); err != nil {
		return Post{}, err
	}
	p.Status = Status(status)
	p.Visibility = Visibility(visibility)
	p.Format = Format(format)
	if file.Name != "" {
		if p.Format == FormatImage {
			file.MIME, file.Width, file.Height = fileMIME, fileWidth, fileHeight
			file.Image = imageFacts(imageFrames, imageAnimated)
			file.OriginalWarning = originalImageWarning
		}
		file.Lines = p.sourceLineCount
		if counts.Valid {
			var levels LogLevelCounts
			if json.Unmarshal([]byte(counts.String), &levels) != nil {
				return Post{}, ErrFileStorage
			}
			file.LogCounts, file.LevelCounts = &levels, levels.values()
		}
		if jsonIndex.Valid {
			var index JSONIndex
			if json.Unmarshal([]byte(jsonIndex.String), &index) != nil {
				return Post{}, ErrFileStorage
			}
			file.JSONRoot, file.JSONDepth = index.Root.Type, &index.Depth
			if index.Root.Container() {
				file.JSONCount = &index.Root.Count
			}
		}
		if csvStats.Valid {
			var stats CSVStats
			if json.Unmarshal([]byte(csvStats.String), &stats) != nil || !stats.valid(file.SizeBytes) {
				return Post{}, ErrFileStorage
			}
			file.CSV = &stats
		}
		p.File = &file
	} else {
		p.ReadingMinutes = readingMinutes(p.WordCount)
	}
	return p, nil
}

// args collects query arguments and returns their placeholders, for queries
// built from optional conditions.
type args []any

func (a *args) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

func queryPosts(ctx context.Context, q querier, query string, args ...any) ([]Post, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("posts: query: %w", err)
	}
	defer rows.Close()
	var out []Post
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, fmt.Errorf("posts: scan: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("posts: rows: %w", err)
	}
	return out, nil
}

func (s *Service) getActivePost(ctx context.Context, q querier, a Actor, id string) (Post, error) {
	return s.findPost(ctx, q, a, id, activeFormat("p"))
}

// getPost returns the actor's own post in its team while the actor is an
// enabled member; anything else is ErrNotFound.
func (s *Service) getPost(ctx context.Context, q querier, a Actor, id string) (Post, error) {
	return s.findPost(ctx, q, a, id, "")
}

func (s *Service) findPost(ctx context.Context, q querier, a Actor, id, formatFilter string) (Post, error) {
	var ar args
	where := append([]string{"p.id = " + ar.add(id)}, scopeWhere(&ar, a, ScopeMine, s.teams, "p")...)
	if formatFilter != "" {
		where = append(where, formatFilter)
	}
	var source string
	p, err := scanPost(q.QueryRowContext(ctx, postSelect+`, p.artifact_html`+postFrom+
		` WHERE `+strings.Join(where, " AND "), ar...), &source)
	if errors.Is(err, sql.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	p.ArtifactHTML = source
	return p, err
}

// activePersonaID returns the id of the owner's active persona with handle,
// or a ValidationError on field that lists the valid handles.
func activePersonaID(ctx context.Context, q querier, ownerID, field, handle string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx,
		`SELECT id FROM personas WHERE user_id = $1 AND handle = $2 AND archived_at IS NULL`,
		ownerID, handle).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("posts: lookup persona: %w", err)
	}
	handles, err := activeHandles(ctx, q, ownerID)
	if err != nil {
		return 0, err
	}
	msg := fmt.Sprintf("unknown persona %q", handle)
	if handle == "" {
		msg = "required"
	}
	if len(handles) == 0 {
		return 0, invalid(field, msg+"; create one in settings")
	}
	return 0, invalid(field, msg+"; use one of: "+strings.Join(handles, ", "))
}

func activeHandles(ctx context.Context, q querier, ownerID string) ([]string, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT handle FROM personas WHERE user_id = $1 AND archived_at IS NULL ORDER BY handle`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("posts: query handles: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, fmt.Errorf("posts: scan handle: %w", err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("posts: handle rows: %w", err)
	}
	return out, nil
}

// personaID returns the id of the owner's persona with handle, archived or not.
func personaID(ctx context.Context, q querier, ownerID, handle string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM personas WHERE user_id = $1 AND handle = $2`, ownerID, handle).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("posts: lookup persona: %w", err)
	}
	return id, nil
}

// freeHandle returns base, or base-2, base-3… if the owner already uses it.
func freeHandle(ctx context.Context, tx *store.WriteTx, ownerID, base string) (string, error) {
	h := base
	for n := 2; ; n++ {
		_, err := personaID(ctx, tx, ownerID, h)
		if errors.Is(err, ErrNotFound) {
			return h, nil
		}
		if err != nil {
			return "", err
		}
		h = suffixHandle(base, n)
	}
}

// handleFree returns ErrConflict if the owner already uses handle.
func handleFree(ctx context.Context, tx *store.WriteTx, ownerID, handle string) error {
	_, err := personaID(ctx, tx, ownerID, handle)
	switch {
	case err == nil:
		return fmt.Errorf("%w: persona %q already exists", ErrConflict, handle)
	case errors.Is(err, ErrNotFound):
		return nil
	}
	return err
}

// insertPersona adds a persona for the owner; a used handle is ErrConflict.
func (s *Service) insertPersona(ctx context.Context, tx *store.WriteTx, ownerID string, in PersonaInput, now time.Time) error {
	if err := handleFree(ctx, tx, ownerID, in.Handle); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO personas (user_id, handle, name, brief, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $5)`,
		ownerID, in.Handle, in.Name, in.Brief, s.db.TimeArg(now))
	if err != nil {
		return handleTaken(err, in.Handle, "insert persona")
	}
	return nil
}

// handleTaken maps a unique violation on the owner's handles (a concurrent
// write the transaction did not see) to ErrConflict.
func handleTaken(err error, handle, op string) error {
	if store.IsUniqueViolation(err) {
		return fmt.Errorf("%w: persona %q already exists", ErrConflict, handle)
	}
	return fmt.Errorf("posts: %s: %w", op, err)
}

const personaSelect = `SELECT a.handle, a.name, a.brief, a.archived_at IS NOT NULL, a.created_at, a.updated_at,
	(SELECT count(*) FROM posts p WHERE p.persona_id = a.id AND p.format IN ` + activeFormats + `) AS n
	FROM personas a`

func scanPersona(s scanner) (Persona, error) {
	var a Persona
	if err := s.Scan(&a.Handle, &a.Name, &a.Brief, &a.Archived, store.ScanTime(&a.CreatedAt), store.ScanTime(&a.UpdatedAt), &a.PostCount); err != nil {
		return Persona{}, err
	}
	return a, nil
}

func getPersona(ctx context.Context, q querier, ownerID, handle string) (Persona, error) {
	a, err := scanPersona(q.QueryRowContext(ctx, personaSelect+` WHERE a.user_id = $1 AND a.handle = $2`, ownerID, handle))
	if errors.Is(err, sql.ErrNoRows) {
		return Persona{}, ErrNotFound
	}
	if err != nil {
		return Persona{}, fmt.Errorf("posts: persona: %w", err)
	}
	return a, nil
}

// insertRevision records p as it now is. A team post records its team's id
// and current name, a snapshot later renames do not change.
func (s *Service) insertRevision(ctx context.Context, tx *store.WriteTx, p Post, note, via string, now time.Time) error {
	var team any
	if p.IsTeam() {
		team = p.TeamID
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility,
			format, edit_note, via, created_at, artifact_html, audience_team_id, audience_team_name, file_source_id,
			slug, cover_image_url, canonical_url, alt_text)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13,
			(SELECT t.name FROM teams t WHERE t.id = $13), (SELECT file_source_id FROM posts WHERE id = $1),
			$14, $15, $16, $17)`,
		p.ID, p.Version, p.Title, p.Summary, p.BodyMarkdown, string(p.Status), string(p.Visibility),
		string(p.Format), note, via, s.db.TimeArg(now), p.ArtifactHTML, team, p.Slug, p.CoverImageURL, p.CanonicalURL, p.AltText)
	if err != nil {
		return fmt.Errorf("posts: insert revision: %w", err)
	}
	return nil
}

// postSeq returns the seq of the actor's own post (see getPost); anything
// else is ErrNotFound.
func (s *Service) postSeq(ctx context.Context, q querier, a Actor, id string) (int64, error) {
	var ar args
	where := append([]string{"p.id = " + ar.add(id), activeFormat("p")}, scopeWhere(&ar, a, ScopeMine, s.teams, "p")...)
	var seq int64
	err := q.QueryRowContext(ctx, `SELECT p.seq FROM posts p WHERE `+strings.Join(where, " AND "), ar...).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("posts: lookup: %w", err)
	}
	return seq, nil
}
