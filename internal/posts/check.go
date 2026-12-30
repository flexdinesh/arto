package posts

import (
	"context"
	"errors"

	"github.com/flexdinesh/arto/internal/markdown"
)

// CheckInput is the content accepted by Check. Format defaults to page.
type CheckInput struct {
	Format        Format
	Title         string
	Filename      string
	Summary       string
	AltText       string
	CoverImageURL string
	CanonicalURL  string
	BodyMarkdown  string
	ArtifactHTML  string
}

// CheckResult reports the effective title, rendering metadata, and findings.
// FindingCount includes diagnostics beyond the reported limit.
type CheckResult struct {
	Valid        bool
	Title        string
	Errors       []markdown.Finding
	Warnings     []markdown.Finding
	Headings     []markdown.Heading
	WordCount    int
	Slides       int
	FindingCount int
	Validation   Validation
}

// Check applies the write rules to an artifact's content without persisting it.
func (s *Service) Check(ctx context.Context, userID string, in CheckInput) (CheckResult, error) {
	if err := requireOwner(userID); err != nil {
		return CheckResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return CheckResult{}, err
	}
	c := content{
		format: in.Format, title: in.Title, body: in.BodyMarkdown, artifact: in.ArtifactHTML,
		summary: in.Summary, alt: in.AltText, cover: in.CoverImageURL, canonical: in.CanonicalURL,
		status: StatusDraft,
	}
	if c.format == "" {
		c.format = FormatPage
	}
	err := c.checkCreate(in.Filename)
	out := CheckResult{
		Valid: err == nil, Title: c.title,
		Errors: []markdown.Finding{}, Warnings: []markdown.Finding{},
		Headings:  append([]markdown.Heading{}, c.rendered.Headings...),
		WordCount: c.rendered.Words, Slides: c.rendered.Slides,
		FindingCount: c.rendered.FindingCount,
	}
	for _, f := range c.rendered.Findings {
		if f.Severity == markdown.Error {
			out.Errors = append(out.Errors, f)
		} else {
			out.Warnings = append(out.Warnings, f)
		}
	}
	if err != nil && len(out.Errors) == 0 {
		var validation *ValidationError
		if !errors.As(err, &validation) {
			return CheckResult{}, err
		}
		out.Errors = append(out.Errors, markdown.Finding{
			Rule: validation.Field, Severity: markdown.Error, Message: validation.Message,
		})
		out.FindingCount++
	}
	if len(out.Errors)+len(out.Warnings) > markdown.MaxFindings {
		out.Warnings = out.Warnings[:markdown.MaxFindings-len(out.Errors)]
	}
	out.Validation = c.validation(SourceChecked, nil)
	out.Validation.Valid = out.Valid
	out.Validation.Findings = append(append([]markdown.Finding{}, out.Errors...), out.Warnings...)
	out.Validation.FindingCount = out.FindingCount
	out.Validation.Truncated = out.FindingCount > len(out.Validation.Findings)
	if out.Valid {
		out.Validation.VerifiedFields = []string{"format", "title", "filename", "summary", "cover_image_url", "canonical_url", "body_markdown"}
		if c.format.hasDocument() {
			out.Validation.VerifiedFields = append(out.Validation.VerifiedFields, "artifact_html")
		}
	} else if c.titleOrigin == "" {
		out.Title, out.Validation.Title = "", ""
	}
	return out, nil
}
