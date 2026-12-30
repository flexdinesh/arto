package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/posts"
)

// Only display facts cross the API. File descriptors, revision bodies and
// internal attribution identifiers never belong in the inspector.
type spaDetails struct {
	Version     int             `json:"version"`
	CanGroup    bool            `json:"canGroup"`
	Facts       []spaFact       `json:"facts"`
	FileName    string          `json:"fileName"`
	PublishedAt *time.Time      `json:"publishedAt,omitempty"`
	Cover       string          `json:"cover"`
	Canonical   string          `json:"canonical"`
	Owner       *spaDetailOwner `json:"owner,omitempty"`
}

type spaFact struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type spaDetailOwner struct {
	CreatedAt time.Time          `json:"createdAt"`
	Slug      string             `json:"slug"`
	Preview   *spaDetailPreview  `json:"preview,omitempty"`
	Revisions []spaRevisionEntry `json:"revisions"`
}

type spaDetailPreview struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Image       string `json:"image"`
}

type spaRevisionEntry struct {
	Version    int          `json:"version"`
	CreatedAt  time.Time    `json:"createdAt"`
	Status     posts.Status `json:"status"`
	Visibility string       `json:"visibility"`
	Team       string       `json:"team"`
	Note       string       `json:"note"`
	Via        string       `json:"via"`
}

func (h *Handler) spaDetails(w http.ResponseWriter, r *http.Request, u identity.User) {
	id := linkpreview.PostIDFromPathSegment(r.PathValue("id"))
	rd, _, err := h.readablePost(r, id)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	p := rd.Post
	out := spaDetails{
		Version: p.Version, Facts: spaArtifactFacts(p),
		CanGroup: rd.Author || (!rd.Public && h.teamsOn()),
	}
	if p.IsFile() {
		out.FileName = fileName(p)
	}
	if rd.Author || p.IsFile() {
		out.Cover, out.Canonical = p.CoverImageURL, p.CanonicalURL
	}
	if (rd.Author || p.IsFile() || p.HasDocument()) && !p.PublishedAt.IsZero() {
		out.PublishedAt = &p.PublishedAt
	}
	if rd.Author {
		actor := posts.Actor{UserID: u.ID, TeamID: p.TeamID}
		revs, err := h.posts.Revisions(r.Context(), actor, p.ID)
		if err != nil {
			h.spaFail(w, r, err)
			return
		}
		owner := &spaDetailOwner{CreatedAt: p.CreatedAt, Slug: p.Slug, Revisions: make([]spaRevisionEntry, 0, len(revs))}
		b := base{Teams: h.teamsOn()}
		for _, rev := range revs {
			audience := b.Vis(rev.Visibility, rev.TeamName)
			owner.Revisions = append(owner.Revisions, spaRevisionEntry{
				Version: rev.Version, CreatedAt: rev.CreatedAt, Status: rev.Status,
				Visibility: audience.Kind, Team: audience.Team, Note: capitalize(rev.EditNote), Via: historySource(rev.Via),
			})
		}
		if !h.local() && p.IsPublished() && p.IsLink() {
			m := linkpreview.Post(h.preview(), p, p.AuthorName)
			owner.Preview = &spaDetailPreview{Title: m.Title, Description: m.Description, Image: m.Image}
		}
		out.Owner = owner
	}
	_ = json.NewEncoder(w).Encode(out)
}

func spaArtifactFacts(p posts.Post) []spaFact {
	facts := []spaFact{}
	add := func(label, value string) {
		facts = append(facts, spaFact{Label: label, Value: value})
	}
	f := p.File
	if f == nil {
		if metric := artifactMetric(p); metric != "" {
			add("Size", metric)
		}
		return facts
	}
	quantity := func(n int, unit string) string {
		if n != 1 {
			unit += "s"
		}
		return thousands(n) + " " + unit
	}
	size := quantity(int(f.SizeBytes), "byte")
	if f.JSONRoot == "" && f.CSV == nil && f.Image == nil {
		size += " · " + quantity(f.Lines, "line")
	}
	add("Size", size)
	if i := f.Image; i != nil {
		add("Dimensions", fmt.Sprintf("%d × %d px", f.Width, f.Height))
		add("Media type", f.MIME)
		if i.Frames > 0 {
			add("Frames", thousands(i.Frames))
		}
		motion := "Static"
		if i.Animated {
			motion = "Animated"
			if f.MIME == "image/svg+xml" {
				motion = "SVG animation"
			}
		}
		add("Motion", motion)
		alt := p.AltText
		if alt == "" {
			alt = "None"
		}
		add("Alt text", alt)
	}
	if f.JSONRoot != "" {
		add("Root type", f.JSONRoot)
	}
	if f.JSONCount != nil {
		add("Top-level items", thousands(*f.JSONCount))
	}
	if f.JSONDepth != nil {
		add("Maximum depth", thousands(*f.JSONDepth))
	}
	if c := f.CSV; c != nil {
		add("Records", thousands(c.Records))
		add("Data rows", thousands(c.Rows))
		add("Maximum columns", thousands(c.MaxColumns))
		header := "None"
		if c.HasHeader {
			header = "First record"
		}
		add("Saved header", header)
		add("Uneven records", thousands(c.RaggedRecords))
		add("Formula-like cells", thousands(c.FormulaCells))
	}
	add("SHA-256", f.SHA256)
	if f.LogCounts != nil {
		for _, entry := range f.LogCounts.Entries() {
			add(entry.Label, thousands(entry.Count))
		}
	}
	return facts
}
