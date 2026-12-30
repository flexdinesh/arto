package agentops

import (
	"context"

	"github.com/flexdinesh/arto/internal/posts"
)

// FileSource pointers preserve explicitly empty inline input.
type FileSource = posts.FileSource

type BeginArtifactUploadInput struct {
	Format    string `json:"format" jsonschema:"File format: txt, log, json, csv or image."`
	SizeBytes *int64 `json:"size_bytes" jsonschema:"Exact source size, up to 26214400 bytes for TXT, Log, JSON and CSV or 5242880 bytes for Image. Only txt and log accept zero bytes."`
	SHA256    string `json:"sha256,omitempty" jsonschema:"Optional 64-character hexadecimal SHA-256 for the original bytes."`
}

type PutArtifactChunkInput struct {
	UploadID   string `json:"upload_id"`
	Offset     int64  `json:"offset"`
	DataBase64 string `json:"data_base64"`
}

type AbortArtifactUploadInput struct {
	UploadID string `json:"upload_id"`
}

type ReadArtifactFileInput struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Offset  int64  `json:"offset"`
	Limit   int    `json:"limit"`
}

type CheckArtifactFileInput struct {
	CheckPostInput
	BodyMarkdown *string    `json:"body_markdown,omitempty"`
	ArtifactHTML *string    `json:"artifact_html,omitempty"`
	File         FileSource `json:"file"`
}

type CreateArtifactFileInput struct {
	CreatePostInput
	BodyMarkdown *string    `json:"body_markdown,omitempty"`
	ArtifactHTML *string    `json:"artifact_html,omitempty"`
	File         FileSource `json:"file"`
}

type UpdateArtifactFileInput struct {
	UpdatePostInput
	File *FileSource `json:"file,omitempty"`
}

func (s *Service) BeginArtifactUpload(ctx context.Context, caller Caller, in BeginArtifactUploadInput) (posts.UploadProgress, error) {
	if caller.missing() {
		return posts.UploadProgress{}, ErrMissingOwner
	}
	if in.SizeBytes == nil {
		return posts.UploadProgress{}, &posts.ValidationError{Field: "size_bytes", Message: "declare the exact size in bytes"}
	}
	if !posts.Format(in.Format).IsReadableFile() {
		return posts.UploadProgress{}, &posts.ValidationError{Field: "format", Message: "use txt, log, json, csv or image"}
	}
	return s.posts.BeginArtifactUpload(ctx, caller.actor(), posts.Format(in.Format), *in.SizeBytes, in.SHA256)
}

func (s *Service) PutArtifactChunk(ctx context.Context, caller Caller, in PutArtifactChunkInput) (posts.UploadProgress, error) {
	if caller.missing() {
		return posts.UploadProgress{}, ErrMissingOwner
	}
	return s.posts.PutArtifactChunk(ctx, caller.actor(), in.UploadID, in.Offset, in.DataBase64)
}

func (s *Service) AbortArtifactUpload(ctx context.Context, caller Caller, in AbortArtifactUploadInput) error {
	if caller.missing() {
		return ErrMissingOwner
	}
	return s.posts.AbortArtifactUpload(ctx, caller.actor(), in.UploadID)
}

func (s *Service) ReadArtifactFile(ctx context.Context, caller Caller, in ReadArtifactFileInput) (posts.FileRange, error) {
	if caller.missing() {
		return posts.FileRange{}, ErrMissingOwner
	}
	return s.posts.ReadArtifactFile(ctx, caller.actor(), in.ID, in.Version, in.Offset, in.Limit)
}

func fileInput(format string, file *FileSource) error {
	if !posts.Format(format).IsReadableFile() {
		return &posts.ValidationError{Field: "format", Message: "use txt, log, json, csv or image when supplying a file"}
	}
	if file == nil {
		return &posts.ValidationError{Field: "file", Message: "supply exactly one of file.data_base64, file.upload_id or, for text formats, file.text"}
	}
	return nil
}

func (s *Service) checkFile(ctx context.Context, caller Caller, in CheckPostInput) (CheckPostResult, error) {
	if err := fileInput(in.Format, in.File); err != nil {
		return CheckPostResult{}, err
	}
	receipt, err := s.CheckArtifactFile(ctx, caller, CheckArtifactFileInput{CheckPostInput: in, File: *in.File}, posts.Format(in.Format).FileValidator())
	if err != nil {
		return CheckPostResult{}, err
	}
	validation := posts.Validation{
		Valid: true, Format: receipt.Format, Title: receipt.Title, TitleOrigin: receipt.TitleOrigin,
		Source: posts.SourceChecked, VerifiedFields: []string{"format", "title", "summary", "cover_image_url", "canonical_url", "file"},
		FindingCount: receipt.FindingCount, Truncated: receipt.Truncated,
	}
	if receipt.Stats.Lines != nil {
		validation.Metric = &posts.Metric{Kind: "lines", Value: *receipt.Stats.Lines}
	} else if receipt.Format == posts.FormatCSV && receipt.Stats.Rows != nil {
		validation.Metric = &posts.Metric{Kind: "rows", Value: *receipt.Stats.Rows}
	} else if receipt.Format == posts.FormatJSON {
		validation.Metric = &posts.Metric{Kind: "source_bytes", Value: int(receipt.ByteCount)}
	} else if receipt.Format == posts.FormatImage && receipt.Stats.Width != nil && receipt.Stats.Height != nil {
		validation.Metric = &posts.Metric{Kind: "dimensions", Width: *receipt.Stats.Width, Height: *receipt.Stats.Height}
		validation.VerifiedFields = append(validation.VerifiedFields, "alt_text")
	}
	return CheckPostResult{Valid: true, Title: receipt.Title, FindingCount: receipt.FindingCount,
		Validation: validation, FileValidation: &receipt}, nil
}

func (s *Service) createFile(ctx context.Context, caller Caller, in CreatePostInput) (PostSummary, error) {
	if err := fileInput(in.Format, in.File); err != nil {
		return PostSummary{}, err
	}
	commit, err := s.CreateArtifactFile(ctx, caller, CreateArtifactFileInput{CreatePostInput: in, File: *in.File}, posts.Format(in.Format).FileValidator())
	if err != nil {
		return PostSummary{}, err
	}
	return s.fileSummary(commit), nil
}

func (s *Service) updateFile(ctx context.Context, caller Caller, in UpdatePostInput) (PostSummary, error) {
	p, err := s.posts.Get(ctx, caller.actor(), in.ID)
	if err != nil {
		return PostSummary{}, err
	}
	if !p.Format.IsReadableFile() || (in.Format != nil && *in.Format != string(p.Format)) {
		return PostSummary{}, &posts.ValidationError{Field: "format", Message: "replace the file in its existing format"}
	}
	in.Format = nil
	commit, err := s.UpdateArtifactFile(ctx, caller, UpdateArtifactFileInput{UpdatePostInput: in, File: in.File}, p.Format, p.Format.FileValidator())
	if err != nil {
		return PostSummary{}, err
	}
	return s.fileSummary(commit), nil
}

func (s *Service) fileSummary(commit posts.FileCommit) PostSummary {
	// Get links for the committed snapshot rather than whatever version is
	// current when a staged write is replayed.
	m := posts.Metadata{ID: commit.ID, Version: commit.Version}
	if commit.Metadata != nil {
		m = *commit.Metadata
	}
	if !s.TeamsEnabled() && m.Visibility == string(posts.VisibilityTeam) {
		m.Visibility = string(posts.VisibilityPrivate)
	}
	url, adminURL := s.links.PostLinks(posts.Post{ID: m.ID, Slug: m.Slug, Status: posts.Status(m.Status)})
	v := fileMetadataValidation(m)
	if commit.Validation != nil {
		v.Source, v.FindingCount, v.Truncated = posts.SourceChecked, commit.Validation.FindingCount, commit.Validation.Truncated
	}
	return PostSummary{ArtifactMetadata: ArtifactMetadata{Metadata: m, URL: url},
		AdminURL: adminURL, Validation: v, FileValidation: commit.Validation}
}

func fileMetadataValidation(m posts.Metadata) posts.Validation {
	return posts.Validation{Valid: true, Format: posts.Format(m.Format), Title: m.Title, Metric: m.Metric,
		Source: posts.SourceMetadataOnly, ID: m.ID, Version: m.Version}
}

func (s *Service) CheckArtifactFile(ctx context.Context, caller Caller, in CheckArtifactFileInput, validate posts.FileValidator) (posts.FileValidation, error) {
	if caller.missing() {
		return posts.FileValidation{}, ErrMissingOwner
	}
	if in.BodyMarkdown != nil || in.ArtifactHTML != nil {
		return posts.FileValidation{}, &posts.ValidationError{Field: "file", Message: "omit body_markdown and artifact_html when supplying a file"}
	}
	return s.posts.CheckFile(ctx, caller.actor(), posts.CheckInput{
		Format: posts.Format(in.Format), Title: in.Title, Filename: in.Filename, Summary: in.Summary,
		CoverImageURL: in.CoverImageURL, CanonicalURL: in.CanonicalURL, AltText: in.AltText,
		BodyMarkdown: in.CheckPostInput.BodyMarkdown, ArtifactHTML: in.CheckPostInput.ArtifactHTML,
	}, in.File, validate)
}

func (s *Service) CreateArtifactFile(ctx context.Context, caller Caller, in CreateArtifactFileInput, validate posts.FileValidator) (posts.FileCommit, error) {
	if caller.missing() {
		return posts.FileCommit{}, ErrMissingOwner
	}
	if in.BodyMarkdown != nil || in.ArtifactHTML != nil {
		return posts.FileCommit{}, &posts.ValidationError{Field: "file", Message: "omit body_markdown and artifact_html when supplying a file"}
	}
	return s.posts.CreateArtifactFile(ctx, posts.CreateInput{
		Actor: caller.actor(), Via: caller.Via, Persona: in.Persona, Format: posts.Format(in.Format),
		Title: in.Title, Filename: in.Filename, Summary: in.Summary, Slug: in.Slug,
		CoverImageURL: in.CoverImageURL, CanonicalURL: in.CanonicalURL, AltText: in.AltText,
		BodyMarkdown: in.CreatePostInput.BodyMarkdown, ArtifactHTML: in.CreatePostInput.ArtifactHTML,
		Status: posts.Status(in.Status), Visibility: posts.Visibility(in.Visibility),
	}, in.File, validate)
}

func (s *Service) UpdateArtifactFile(ctx context.Context, caller Caller, in UpdateArtifactFileInput, format posts.Format, validate posts.FileValidator) (posts.FileCommit, error) {
	if caller.missing() {
		return posts.FileCommit{}, ErrMissingOwner
	}
	if in.Format != nil {
		return posts.FileCommit{}, &posts.ValidationError{Field: "format", Message: "replace a file in its existing format"}
	}
	var status *posts.Status
	if in.Status != nil {
		status = ptr(posts.Status(*in.Status))
	}
	var visibility *posts.Visibility
	if in.Visibility != nil {
		visibility = ptr(posts.Visibility(*in.Visibility))
	}
	return s.posts.UpdateArtifactFile(ctx, posts.UpdateInput{
		Actor: caller.actor(), Via: caller.Via, ID: in.ID, ExpectedVersion: in.ExpectedVersion, EditNote: in.EditNote,
		Persona: in.Persona, Title: in.Title, Summary: in.Summary, Slug: in.Slug,
		CoverImageURL: in.CoverImageURL, CanonicalURL: in.CanonicalURL, AltText: in.AltText, BodyMarkdown: in.BodyMarkdown, ArtifactHTML: in.ArtifactHTML,
		Status: status, Visibility: visibility,
	}, format, in.File, validate)
}
