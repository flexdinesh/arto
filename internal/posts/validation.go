package posts

import (
	"github.com/flexdinesh/arto/internal/design"
	"github.com/flexdinesh/arto/internal/markdown"
)

type SourceState string

const (
	SourceChecked      SourceState = "checked"
	SourceUnchanged    SourceState = "unchanged"
	SourceMetadataOnly SourceState = "metadata_only"
)

// Validation is a compact receipt shared by preflight and successful writes.
// ID and Version refer to a committed write and are absent on checks.
type Validation struct {
	Valid          bool               `json:"valid"`
	Format         Format             `json:"format"`
	Title          string             `json:"title"`
	TitleOrigin    TitleOrigin        `json:"title_origin,omitempty"`
	Source         SourceState        `json:"source_state"`
	Metric         *Metric            `json:"metric,omitempty"`
	Screens        []design.Screen    `json:"screens,omitempty" jsonschema:"A design preview's screens and options with the keys that select them in a link."`
	VerifiedFields []string           `json:"verified_fields"`
	Findings       []markdown.Finding `json:"findings"`
	FindingCount   int                `json:"finding_count"`
	Truncated      bool               `json:"truncated"`
	ID             string             `json:"id,omitempty"`
	Version        int                `json:"version,omitempty"`
}

func (c content) validation(source SourceState, fields []string) Validation {
	return Validation{
		Valid: true, Format: c.format, Title: c.title, TitleOrigin: c.titleOrigin, Source: source,
		Metric:         primaryMetric(c.format, c.rendered.Words, sourceLines(c.body), c.rendered.Slides, len(c.screens), len(c.artifact)),
		Screens:        c.screens,
		VerifiedFields: append([]string{}, fields...),
		Findings:       append([]markdown.Finding{}, c.rendered.Findings...),
		FindingCount:   c.rendered.FindingCount,
		Truncated:      c.rendered.FindingCount > len(c.rendered.Findings),
	}
}

var createVerifiedFields = []string{
	"format", "title", "filename", "summary", "cover_image_url", "canonical_url",
	"slug", "persona", "status", "visibility", "body_markdown", "artifact_html",
}

func (p *Post) setValidation(c content, source SourceState, fields []string) {
	v := c.validation(source, fields)
	v.ID, v.Version = p.ID, p.Version
	v.Metric = p.primaryMetric()
	p.Validation = v
	p.Findings, p.FindingCount = c.rendered.Findings, c.rendered.FindingCount
}

func updateVerifiedFields(in UpdateInput, checkedBody, checkedDocument bool) []string {
	var fields []string
	for _, field := range []struct {
		name    string
		present bool
	}{
		{"title", in.Title != nil}, {"summary", in.Summary != nil}, {"slug", in.Slug != nil},
		{"cover_image_url", in.CoverImageURL != nil}, {"canonical_url", in.CanonicalURL != nil},
		{"status", in.Status != nil}, {"visibility", in.Visibility != nil}, {"persona", in.Persona != nil},
		{"edit_note", in.EditNote != ""}, {"expected_version", in.ExpectedVersion != 0},
	} {
		if field.present {
			fields = append(fields, field.name)
		}
	}
	if in.Format != nil || checkedBody || checkedDocument {
		fields = append(fields, "format")
	}
	if checkedBody {
		fields = append(fields, "body_markdown")
	}
	if checkedDocument {
		fields = append(fields, "artifact_html")
	}
	return fields
}
