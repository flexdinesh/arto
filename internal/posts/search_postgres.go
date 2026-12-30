package posts

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/flexdinesh/arto/internal/store"
)

// postgresIndex is the Postgres SearchIndex: a weighted tsvector per post in
// post_search, written in the same transaction as the post.
type postgresIndex struct{ db *store.DB }

// NewPostgresIndex returns the tsvector SearchIndex of a Postgres database.
func NewPostgresIndex(db *store.DB) SearchIndex { return postgresIndex{db: db} }

func (postgresIndex) IndexTx(ctx context.Context, tx *store.WriteTx, seqs ...int64) error {
	// One statement per seq keeps the SERIALIZABLE predicate lock on the
	// post's row rather than on the posts table.
	for _, seq := range seqs {
		if _, err := tx.ExecContext(ctx, indexPosts+`p.seq = $1`+indexUpsert, seq); err != nil {
			return fmt.Errorf("posts: index post: %w", err)
		}
	}
	return nil
}

func (postgresIndex) IndexPersonaTx(ctx context.Context, tx *store.WriteTx, personaID int64) error {
	if _, err := tx.ExecContext(ctx, indexPosts+`p.persona_id = $1`+indexUpsert, personaID); err != nil {
		return fmt.Errorf("posts: index persona posts: %w", err)
	}
	return nil
}

// RemoveTx deletes the documents; deleting a post also cascades to its own.
func (postgresIndex) RemoveTx(ctx context.Context, tx *store.WriteTx, seqs ...int64) error {
	for _, seq := range seqs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM post_search WHERE post_seq = $1`, seq); err != nil {
			return fmt.Errorf("posts: remove search document: %w", err)
		}
	}
	return nil
}

// indexPosts computes the weighted search document (title A, summary B,
// persona handle and name C, body D) of the posts matching the appended
// WHERE condition. Hyphens separate words (postgresMatchExpr does the same),
// so "alice-2" is found by "2" rather than indexed as "-2".
const indexPosts = `
	INSERT INTO post_search (post_seq, document)
	SELECT p.seq,
		setweight(to_tsvector('arto_search', replace(p.title, '-', ' ')), 'A') ||
		setweight(to_tsvector('arto_search', replace(p.summary, '-', ' ')), 'B') ||
		setweight(to_tsvector('arto_search', replace(a.handle || ' ' || a.name, '-', ' ')), 'C') ||
		setweight(to_tsvector('arto_search', CASE WHEN p.format IN ` + bodyIndexedFormats + `
			THEN replace(p.body_text, '-', ' ') ELSE replace(COALESCE(f.name, ''), '-', ' ') || ' ' || translate(COALESCE(f.name, ''), '-._', '   ') END), 'D')
	FROM posts p JOIN personas a ON a.id = p.persona_id
	LEFT JOIN post_file_sources f ON f.id = p.file_source_id AND f.post_id = p.id
	WHERE `

const indexUpsert = ` ON CONFLICT (post_seq) DO UPDATE SET document = excluded.document`

// Search ranks matches with weights title 1.0, summary 0.4, persona 0.2,
// body 0.1. Snippets are built for the returned hits only; sentinel
// characters in the body are dropped first so only matches are marked.
func (x postgresIndex) Search(ctx context.Context, q IndexQuery) ([]IndexHit, error) {
	if err := requireActor(q.Actor); err != nil {
		return nil, err
	}
	match := postgresMatchExpr(searchText(q.Text))
	if match == "" {
		return nil, nil
	}
	var a args
	queryArg := a.add(match)
	where := indexFilters(&a, q, "sp")
	page := ""
	switch {
	case q.Limit > 0:
		page = " LIMIT " + a.add(q.Limit) + " OFFSET " + a.add(max(q.Offset, 0))
	case q.Offset > 0:
		page = " OFFSET " + a.add(q.Offset)
	}
	snippet := "''"
	if q.Snippets {
		start, end := a.add(markOpen), a.add(markClose)
		snippet = `CASE WHEN ` + bodyIndexedFormat("p") + ` THEN ts_headline('arto_search', translate(p.body_text, ` + start + `::text || ` + end + `::text, ''), hit.query,
			'StartSel=' || ` + start + `::text || ', StopSel=' || ` + end + `::text || ', MaxWords=24, MinWords=12, MaxFragments=1') ELSE '' END`
	}
	query := `SELECT hit.seq, hit.rank, ` + snippet + `
		FROM (
			SELECT sp.seq, sp.published_at, sp.id, q.query, ts_rank_cd('{0.1, 0.2, 0.4, 1.0}', s.document, q.query) AS rank
			FROM to_tsquery('arto_search', ` + queryArg + `) AS q(query)
			JOIN post_search s ON s.document @@ q.query
			JOIN posts sp ON sp.seq = s.post_seq
			WHERE ` + strings.Join(where, " AND ") + `
			ORDER BY rank DESC, sp.published_at DESC, sp.id DESC` + page + `
		) hit
		JOIN posts p ON p.seq = hit.seq
		ORDER BY hit.rank DESC, hit.published_at DESC, hit.id DESC`
	rows, err := x.db.Read.QueryContext(ctx, query, a...)
	if err != nil {
		return nil, fmt.Errorf("posts: search: %w", err)
	}
	defer rows.Close()
	return scanHits(rows, markOpen, markClose)
}

// postgresMatchExpr turns free text into quoted, &-joined to_tsquery prefix
// terms. It returns "" if no term has a letter or digit.
func postgresMatchExpr(q string) string {
	// Keep whitespace-separated terms for to_tsquery, which tokenizes each
	// quoted term. Treat hyphens as word separators as in indexPosts.
	quote := strings.NewReplacer(`\`, `\\`, `'`, `''`, "-", " ")
	var terms []string
	for _, t := range strings.Fields(q) {
		if !strings.ContainsFunc(t, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		terms = append(terms, `'`+quote.Replace(t)+`':*`)
		if len(terms) == maxQueryTerms {
			break
		}
	}
	return strings.Join(terms, " & ")
}
