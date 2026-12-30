package posts

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"unicode"

	"github.com/flexdinesh/arto/internal/store"
)

// sqliteIndex is the SQLite FTS5 SearchIndex. Triggers keep posts_fts in
// step with posts and personas in the writing transaction, so its write
// methods do nothing.
type sqliteIndex struct{ db *store.DB }

// NewSQLiteIndex returns the FTS5 SearchIndex of a SQLite database.
func NewSQLiteIndex(db *store.DB) SearchIndex { return sqliteIndex{db: db} }

func (sqliteIndex) IndexTx(context.Context, *store.WriteTx, ...int64) error     { return nil }
func (sqliteIndex) IndexPersonaTx(context.Context, *store.WriteTx, int64) error { return nil }
func (sqliteIndex) RemoveTx(context.Context, *store.WriteTx, ...int64) error    { return nil }

// Search starts with the FTS matches, then scopes them to the actor and
// filters. The bm25 weights follow the FTS column order: title, summary,
// persona, body. Column 3 is the body text used for snippets.
func (x sqliteIndex) Search(ctx context.Context, q IndexQuery) ([]IndexHit, error) {
	if err := requireActor(q.Actor); err != nil {
		return nil, err
	}
	match := sqliteMatchExpr(searchText(q.Text))
	if match == "" {
		return nil, nil
	}
	var a args
	snippet := "''"
	startMark, endMark := "", ""
	if q.Snippets {
		startMark, endMark = sqliteSnippetMarks()
		snippet = "CASE WHEN " + bodyIndexedFormat("p") + " THEN snippet(posts_fts, 3, " + a.add(startMark) + ", " + a.add(endMark) + ", ' … ', 24) ELSE '' END"
	}
	where := append([]string{"posts_fts MATCH " + a.add(match)}, indexFilters(&a, q, "p")...)
	query := `SELECT p.seq, -bm25(posts_fts, 1.0, 0.4, 0.2, 0.1), ` + snippet + `
		FROM posts_fts CROSS JOIN posts p ON p.seq = posts_fts.rowid
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY bm25(posts_fts, 1.0, 0.4, 0.2, 0.1) ASC, p.published_at DESC, p.id DESC`
	switch {
	case q.Limit > 0:
		query += " LIMIT " + a.add(q.Limit) + " OFFSET " + a.add(max(q.Offset, 0))
	case q.Offset > 0:
		query += " LIMIT -1 OFFSET " + a.add(q.Offset)
	}
	rows, err := x.db.Read.QueryContext(ctx, query, a...)
	if err != nil {
		return nil, fmt.Errorf("posts: search: %w", err)
	}
	defer rows.Close()
	return scanHits(rows, startMark, endMark)
}

// sqliteMatchExpr turns free text into quoted, AND-joined FTS5 prefix
// terms. It returns "" if no term has a letter or digit.
func sqliteMatchExpr(q string) string {
	words := strings.FieldsFunc(q, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	})
	var terms []string
	for _, word := range words {
		// Keep marks attached to letters or digits for the FTS tokenizer.
		word = strings.TrimLeftFunc(word, unicode.IsMark)
		if word == "" {
			continue
		}
		terms = append(terms, `"`+word+`"*`)
		if len(terms) == maxQueryTerms {
			break
		}
	}
	return strings.Join(terms, " AND ")
}

func sqliteSnippetMarks() (string, string) {
	// FTS5 inserts these into the indexed text verbatim. A fresh nonce
	// prevents stored text from supplying its own highlight delimiters.
	nonce := rand.Text()
	return markOpen + nonce + markOpen, markClose + nonce + markClose
}
