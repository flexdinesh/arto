package posts

import (
	"context"
	"fmt"
	"html"
	"strings"
	"unicode"

	"github.com/flexdinesh/arto/internal/store"
)

// SearchIndex is the full-text index behind Search and AdminList's text
// filter. Each engine has its own (NewSQLiteIndex, NewPostgresIndex) and
// internal/backends picks it. The index owns only what differs between engines:
// keeping documents current, tokenizing, matching, ranking and snippets.
// Service hydrates its hits with the read rule's SQL, so an index can never
// widen what a search returns.
type SearchIndex interface {
	// IndexTx brings the documents of the posts with these seqs up to date
	// inside tx, after they were inserted or changed.
	IndexTx(ctx context.Context, tx *store.WriteTx, seqs ...int64) error
	// IndexPersonaTx re-indexes every post of the persona inside tx, after
	// its handle or name changed.
	IndexPersonaTx(ctx context.Context, tx *store.WriteTx, personaID int64) error
	// RemoveTx drops the documents of the posts with these seqs inside tx,
	// before the posts are deleted.
	RemoveTx(ctx context.Context, tx *store.WriteTx, seqs ...int64) error
	// Search returns the actor's matches under its scope, best match first.
	// An empty user or team is a validation error; text without a letter or
	// digit matches nothing.
	Search(ctx context.Context, q IndexQuery) ([]IndexHit, error)
}

// IndexQuery asks a SearchIndex for one actor's matches under Scope (see
// scopeWhere); Teams is set by Service from Options.Teams. Text is free text:
// each word is an AND-joined prefix term and no index syntax gets through.
// Empty Status, Format or Persona (a normalized handle) match any. Archived
// posts match only when Archived asks for them.
// A nonempty Formats restricts matches to any of those active formats. Limit
// <= 0 returns every match from Offset on. Snippets asks for body snippets.
type IndexQuery struct {
	Actor    Actor
	Scope    Scope
	Teams    bool
	Text     string
	Status   Status
	Format   Format
	Formats  []Format
	Persona  string
	Archived Archived
	Limit    int
	Offset   int
	Snippets bool
}

// IndexHit is one match. Rank is higher for better matches and comparable
// only within one Search call. Snippet is HTML-escaped body text with
// matches wrapped in <mark>, or empty unless IndexQuery.Snippets was set.
type IndexHit struct {
	Seq     int64
	Rank    float64
	Snippet string
}

// searchText caps free search text at maxQueryRunes.
func searchText(q string) string {
	if r := []rune(q); len(r) > maxQueryRunes {
		return string(r[:maxQueryRunes])
	}
	return q
}

// hasTerm reports whether q has a searchable term, i.e. a letter or digit.
// Both indexes build terms only from words containing one.
func hasTerm(q string) bool {
	return strings.ContainsFunc(q, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

const (
	markOpen  = "\x02"
	markClose = "\x03"
)

// safeSnippet escapes search snippet text, turning sentinel delimiters into <mark>.
func safeSnippet(s, startMark, endMark string) string {
	s = html.EscapeString(s)
	s = strings.ReplaceAll(s, startMark, "<mark>")
	return strings.ReplaceAll(s, endMark, "</mark>")
}

// formatFilter matches any of the selected formats in the library and both indexes.
func formatFilter(a *args, p string, formats []Format) string {
	params := make([]string, len(formats))
	for i, format := range formats {
		params[i] = a.add(string(format))
	}
	return p + ".format IN (" + strings.Join(params, ", ") + ")"
}

// indexFilters returns q's scope and filter conditions on the posts table
// aliased p, for both indexes.
func indexFilters(a *args, q IndexQuery, p string) []string {
	where := archivedWhere(activeScopeWhere(a, q.Actor, q.Scope, q.Teams, p), q.Archived, p)
	if q.Status != "" {
		where = append(where, p+".status = "+a.add(string(q.Status)))
	}
	if q.Format != "" {
		where = append(where, p+".format = "+a.add(string(q.Format)))
	}
	if len(q.Formats) > 0 {
		where = append(where, formatFilter(a, p, q.Formats))
	}
	if q.Persona != "" {
		// The scope already limits the authors.
		where = append(where, p+".persona_id IN (SELECT id FROM personas WHERE handle = "+a.add(q.Persona)+")")
	}
	return where
}

// scanHits reads (seq, rank, snippet) rows; snippets are raw text with the
// given marks.
func scanHits(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}, startMark, endMark string) ([]IndexHit, error) {
	var hits []IndexHit
	for rows.Next() {
		var (
			h    IndexHit
			snip string
		)
		if err := rows.Scan(&h.Seq, &h.Rank, &snip); err != nil {
			return nil, fmt.Errorf("posts: scan index hit: %w", err)
		}
		if snip != "" {
			h.Snippet = safeSnippet(snip, startMark, endMark)
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("posts: index hit rows: %w", err)
	}
	return hits, nil
}

// hitSeqs returns the seqs of hits, in order.
func hitSeqs(hits []IndexHit) []int64 {
	seqs := make([]int64, len(hits))
	for i, h := range hits {
		seqs[i] = h.Seq
	}
	return seqs
}

// hydrate returns the published posts for hits the actor may read under sc,
// in hit order. The read rule and status are checked here again, so hits
// the actor may not see are dropped whatever the index returned.
func (s *Service) hydrate(ctx context.Context, actor Actor, sc Scope, hits []IndexHit) ([]SearchHit, error) {
	if len(hits) == 0 {
		return nil, nil
	}
	var a args
	where := append(activeScopeWhere(&a, actor, sc, s.teams, "p"), "p.status = 'published'",
		"p.seq IN ("+s.db.Int64Set(a.add(store.Int64SetArg(hitSeqs(hits))))+")")
	query := postSelect + `, p.seq` + postFrom + ` WHERE ` + strings.Join(where, " AND ")
	rows, err := s.db.Read.QueryContext(ctx, query, a...)
	if err != nil {
		return nil, fmt.Errorf("posts: hydrate hits: %w", err)
	}
	defer rows.Close()
	bySeq := make(map[int64]Post, len(hits))
	for rows.Next() {
		var seq int64
		p, err := scanPost(rows, &seq)
		if err != nil {
			return nil, fmt.Errorf("posts: scan hit: %w", err)
		}
		bySeq[seq] = p
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("posts: hit rows: %w", err)
	}
	out := make([]SearchHit, 0, len(bySeq))
	for _, h := range hits {
		if p, ok := bySeq[h.Seq]; ok {
			out = append(out, SearchHit{Post: p, Snippet: h.Snippet})
			delete(bySeq, h.Seq)
		}
	}
	return out, nil
}
