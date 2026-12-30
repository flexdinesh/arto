package web

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

// Only project editable fields. In particular, never send the post body,
// revision history, group contents or another author's private metadata.
type spaMetadataEdit struct {
	Label         string            `json:"label"`
	Format        string            `json:"format"`
	Home          string            `json:"home"`
	DetailsURL    string            `json:"detailsUrl"`
	Version       int               `json:"version"`
	TitleRequired bool              `json:"titleRequired"`
	CoverEligible bool              `json:"coverEligible"`
	MaxTitle      int               `json:"maxTitle"`
	MaxSlug       int               `json:"maxSlug"`
	MaxSummary    int               `json:"maxSummary"`
	Title         string            `json:"title"`
	Summary       string            `json:"summary"`
	Alt           string            `json:"alt"`
	Cover         string            `json:"cover"`
	Canonical     string            `json:"canonical"`
	Slug          string            `json:"slug"`
	Conflict      bool              `json:"conflict"`
	Errors        map[string]string `json:"errors,omitempty"`
}

type spaAddToPage struct {
	Label         string         `json:"label"`
	Home          string         `json:"home"`
	BackURL       string         `json:"backUrl"`
	NewCollection string         `json:"newCollection"`
	NewSeries     string         `json:"newSeries,omitempty"`
	InSeries      string         `json:"inSeries,omitempty"`
	Query         string         `json:"query"`
	More          bool           `json:"more"`
	Collections   []spaCandidate `json:"collections"`
	Series        []spaCandidate `json:"series"`
	Error         string         `json:"error,omitempty"`
}

type spaCandidate struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Count   int    `json:"count"`
	Version int    `json:"version"`
	In      bool   `json:"in"`
}

type spaEditRedirect struct {
	Redirect string `json:"redirect"`
}

func (h *Handler) spaMetadata(w http.ResponseWriter, r *http.Request, u identity.User) {
	v, status, err := h.metadataEdit(w, r, u.ID)
	switch {
	case err != nil:
		h.spaFail(w, r, err)
	case status == http.StatusBadRequest:
		spaReject(w, status)
	case status == http.StatusSeeOther:
		_ = json.NewEncoder(w).Encode(spaEditRedirect{Redirect: v.DetailsURL})
	default:
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(spaMetadataEdit{
			Label: label(v.Post), Format: formatName(v.Post.Format), Home: v.Home,
			DetailsURL: v.DetailsURL, Version: v.Post.Version, TitleRequired: v.TitleRequired,
			CoverEligible: v.CoverEligible, MaxTitle: v.MaxTitle, MaxSlug: v.MaxSlug, MaxSummary: v.MaxSummary,
			Title: v.Fields.Title, Summary: v.Fields.Summary, Alt: v.Fields.Alt, Cover: v.Fields.Cover,
			Canonical: v.Fields.Canonical, Slug: v.Fields.Slug, Conflict: v.Conflict, Errors: v.Errors,
		})
	}
}

func (h *Handler) spaAddTo(w http.ResponseWriter, r *http.Request, u identity.User) {
	p, err := h.groupablePost(r, u.ID, r.PathValue("id"))
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	a := posts.Actor{UserID: u.ID, TeamID: p.TeamID}
	v, status, err := h.addToPage(w, r, a, p)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	if status == http.StatusBadRequest {
		spaReject(w, status)
		return
	}
	v.Home = h.postHome(r, p)
	v.LibraryURL = libraryReturn(r, v.Home)
	if status == http.StatusSeeOther {
		q := url.Values{}
		if v.Q != "" {
			q.Set("q", v.Q)
		}
		if from := v.LibraryQuery(); from != "" {
			q.Set("from", from)
		}
		target := url.URL{Path: addToPath(p.ID), RawQuery: q.Encode()}
		_ = json.NewEncoder(w).Encode(spaEditRedirect{Redirect: target.String()})
		return
	}
	page := spaAddToPage{
		Label: label(p), Home: v.Home, BackURL: v.BackURL(), NewCollection: v.NewURL(posts.Collection),
		Query: v.Q, More: v.More, Collections: spaCandidates(v.Collections), Series: spaCandidates(v.Series), Error: v.Error,
	}
	if v.In != nil {
		page.InSeries = v.In.Title
	} else {
		page.NewSeries = v.NewURL(posts.Series)
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(page)
}

func spaCandidates(rows []addToRow) []spaCandidate {
	out := make([]spaCandidate, 0, len(rows))
	for _, row := range rows {
		out = append(out, spaCandidate{ID: row.ID, Title: row.Title, Count: row.Count, Version: row.Version, In: row.In})
	}
	return out
}
