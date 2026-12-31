package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/posts"
)

type resolveCaller func(context.Context, *mcp.RequestExtra) (agentops.Caller, error)

type tools struct {
	ops    *agentops.Service
	caller resolveCaller
	local  bool
	// teams is on for hosted Arto with [teams] enabled: reads cover
	// teammates' published team and link artifacts, visibility accepts team
	// and list_personas names the connection's team.
	teams bool
}

func ptr[T any](v T) *T { return &v }

// Team visibility text in schemas, only while teams are on.
const (
	teamVisibility       = " team: every member of this team can read it once published."
	teamListVisibility   = "private, team, link or all (default all)."
	teamOutputVisibility = "private (only the author), team (every member of this team once published) or link (anyone with the link once published)."
)

// Visibility text in local schemas: local artifacts are always private.
const (
	localVisibility       = "private only: local artifacts stay on this computer. Omit it."
	localListVisibility   = "private or all (default all)."
	localOutputVisibility = "private"
)

// appendDescription adds text to a property's description.
func appendDescription(schema *jsonschema.Schema, prop, text string) {
	schema.Properties[prop].Description += text
}

// outputSchema infers Out's schema. With teams off a team property (the
// connection's team on list_personas) is removed; with teams on visibility
// describes team. Local visibility is always private.
func outputSchema[Out any](teams, local bool, path ...string) *jsonschema.Schema {
	schema, err := jsonschema.For[Out](nil)
	if err != nil {
		panic(fmt.Sprintf("infer artifact tool output schema: %v", err))
	}
	obj := schema
	for _, p := range path {
		obj = obj.Properties[p].Items
	}
	if !teams {
		delete(obj.Properties, "team")
	}
	if v, ok := obj.Properties["visibility"]; ok {
		switch {
		case local:
			v.Description = localOutputVisibility
		case teams:
			v.Description = teamOutputVisibility
		}
	}
	return schema
}

func artifactFormatSchema[Input any](compatibilityValues ...any) *jsonschema.Schema {
	schema, err := jsonschema.For[Input](nil)
	if err != nil {
		panic(fmt.Sprintf("infer artifact tool input schema: %v", err))
	}
	schema.Properties["format"].Enum = append([]any{
		string(posts.FormatPage),
		string(posts.FormatMarkdown),
		string(posts.FormatMermaid),
		string(posts.FormatSlides),
		string(posts.FormatHTML),
		string(posts.FormatDesign),
		string(posts.FormatTXT), string(posts.FormatLog), string(posts.FormatJSON), string(posts.FormatCSV), string(posts.FormatImage),
	}, compatibilityValues...)
	if file := schema.Properties["file"]; file != nil {
		file.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
	}
	return schema
}

// Older clients can still call the previous tool names. Discovery advertises
// the artifact names only.
func legacyToolNames(next mcp.MethodHandler) mcp.MethodHandler {
	names := map[string]string{
		"get_posting_guide": "get_artifact_guide",
		"check_post":        "check_artifact",
		"create_post":       "create_artifact",
		"update_post":       "update_artifact",
		"get_post":          "get_artifact",
		"list_posts":        "list_artifacts",
	}
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil {
			if name, ok := names[call.Params.Name]; ok {
				call.Params.Name = name
			}
		}
		return next(ctx, method, req)
	}
}

func (t *tools) register(s *mcp.Server) {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_artifact_guide",
		Title:       "Get artifact guide",
		Description: "Explains how to create or edit pages, Markdown documents, Mermaid diagrams, slides, HTML artifacts, design previews, TXT files, log snapshots, JSON documents, CSV sheets and standalone images in Arto. Includes format requirements and examples. Read once per session before writing.",
		Annotations: readOnly,
	}, t.getGuide)
	personas := &mcp.Tool{
		Name:  "list_personas",
		Title: "List personas",
		Description: "Lists your active personas (handle, name, brief, artifact count). Every artifact is written as one persona: " +
			"pick the one whose brief fits the topic, write in its voice following its brief, and pass its handle as persona to create_artifact.",
		Annotations:  readOnly,
		OutputSchema: outputSchema[agentops.ListPersonasResult](t.teams, t.local),
	}
	if t.teams {
		personas.Description += " The result names the team this connection acts in."
	}
	mcp.AddTool(s, personas, t.listPersonas)
	s.AddResource(&mcp.Resource{
		URI:         agentops.PersonasURI,
		Name:        "personas",
		Title:       "Your personas",
		Description: "Your active personas as markdown: handle, name and brief. Same as list_personas.",
		MIMEType:    "text/markdown",
	}, t.readPersonas)
	createInput := artifactFormatSchema[agentops.CreatePostInput]("")
	updateInput := artifactFormatSchema[agentops.UpdatePostInput](nil)
	create := &mcp.Tool{
		Name:  "create_artifact",
		Title: "Create artifact",
		Description: "Creates a page, Markdown document, Mermaid diagram, slide deck, full-page HTML artifact or design preview as one of your personas (see list_personas). Published by default. Pass status \"draft\" to stage it for review. " +
			"visibility \"link\" lets anyone with the link open the published artifact (it is listed and searchable nowhere); \"private\" keeps it to the user. Omit it to use the user's default from settings. " +
			"Use raw unfenced Mermaid in body_markdown for format mermaid. Otherwise the body is GitHub-flavored Markdown. When you supply a title, start body headings at ##. Give fenced code blocks a language tag. " +
			"format \"markdown\" makes a Markdown document with Preview and Source views and an optional title derived from its leading h1. Run check_artifact before writing. Invalid Markdown is rejected with actionable diagnostics. " +
			"Other formats strip raw HTML outside component fences. " +
			"Use versioned arto-interactive or arto-svg JSON fences with required fallback_markdown, and arto-chart JSON fences (a Vega-Lite subset) for data charts (see get_artifact_guide); max 8 component fences per artifact. " +
			"format \"slides\" makes a slide deck: --- on its own line separates slides (see get_artifact_guide). " +
			"format \"html\" makes a full-page sandboxed artifact from artifact_html, a complete HTML document; body_markdown is its required searchable explanation. HTTPS libraries/assets and public API calls are allowed; read get_artifact_guide for capabilities and the optional CSS kit. " +
			"format \"design\" shows a UI you plan to build so the user can review it on any device: one responsive artifact_html document with an element per screen tagged data-screen=\"Name\", and data-option=\"A: Name\" on alternatives. Arto supplies the widths, theme switch and comparisons; read the guide's Design previews section. " +
			"Use upload_image for embedded or cover images. Returns the stored title, artifact ID, url, version and validation receipt.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
		InputSchema: createInput,
	}
	update := &mcp.Tool{
		Name:  "update_artifact",
		Title: "Update artifact",
		Description: "Partially updates an artifact: omitted (or null) fields stay unchanged; a provided field replaces the stored value. " +
			"An explicit empty string clears summary, cover_image_url or canonical_url. Omit title to keep the stored title, including when replacing the source. An empty title is rejected. Slug \"\" regenerates the slug from the title. " +
			"Call get_artifact first and pass its version as expected_version: if the artifact changed since, the call fails with a conflict and you must re-fetch and retry. " +
			"Every update is kept as a revision, including component source; describe the change in edit_note. body_markdown replaces all prose and component fences together. persona moves the artifact to another active persona. " +
			"visibility switches between link (anyone with the link) and private (only the user); change it only when the user asks. " +
			"format switches between page, markdown, mermaid, slides, html and design. Use check_artifact to review the title, primary metric and findings before writing. HTML and design require artifact_html; changing away from them requires artifact_html \"\" in the same update. Source and explanation are kept together in revisions.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
		InputSchema: updateInput,
	}
	listInput := artifactFormatSchema[agentops.ListPostsInput]()
	teammates := ""
	if t.teams {
		teammates = ", or a teammate's published team or link artifact"
	}
	getDescription := "Returns one artifact you can read: one of the user's own (any status)" + teammates + ", with author and mine. " +
		"Includes body_markdown for legacy formats and artifact_html for HTML and design previews. For TXT, Log, JSON, CSV and Image files use read_artifact_file with the returned version. Only the user's own artifacts can be updated."
	if t.teams {
		teammates = ", and teammates' published team and link artifacts"
	}
	listDescription := "Finds artifacts you can read, most recently updated first: the user's own, including drafts" + teammates + ". " +
		"scope \"mine\" returns only the user's own. Filter by format, full-text query, status, visibility or persona (one of the user's personas; implies mine). " +
		"Archived artifacts are left out; archived \"include\" or \"only\" finds them. " +
		"Returns summaries with author and mine and the total match count. Page with limit and offset."
	if t.local {
		create.Description = "Creates a page, Markdown document, Mermaid diagram, slide deck, full-page HTML artifact or design preview in your local library. Pick a persona from list_personas and follow get_artifact_guide. Use check_artifact to review the title, primary metric and findings before writing. Published by default; use draft for review. Returns the stored title, ID, desktop link, version and validation receipt."
		update.Description = "Partially updates a local artifact and records a revision. Read it with get_artifact and pass its version as expected_version. Omitted or null fields stay unchanged. Supply a nonempty title to rename. Use check_artifact to review the title, primary metric and findings before writing. To leave HTML or design format, pass an empty artifact_html in the same update. Describe the change in edit_note."
		createInput.Properties["visibility"].Description = localVisibility
		updateInput.Properties["visibility"].Description = localVisibility
		listInput.Properties["visibility"].Description = localListVisibility
	}
	if t.teams {
		update.Description = "Updates one of the user's own artifacts; teammates' artifacts are read-only. " + update.Description
		appendDescription(createInput, "visibility", teamVisibility)
		appendDescription(updateInput, "visibility", teamVisibility)
		listInput.Properties["visibility"].Description = teamListVisibility
	}
	create.Description += " For a file, set format txt, log, json, csv or image and supply file with one source. Omit body_markdown and artifact_html. For image, also supply alt_text."
	update.Description += " TXT, Log, JSON, CSV and Image updates require expected_version. Use file for a same-format replacement or omit it to update metadata only. Set alt_text to edit an image description."
	create.OutputSchema = outputSchema[agentops.PostSummary](t.teams, t.local)
	update.OutputSchema = outputSchema[agentops.PostSummary](t.teams, t.local)
	mcp.AddTool(s, &mcp.Tool{
		Name:         "check_artifact",
		Title:        "Check artifact",
		Description:  "Dry run for an artifact's full content. Reports whether the selected format accepts it, the effective title and its origin, the primary metric, and bounded findings with source positions where available. For TXT, Log, JSON, CSV and Image files use file, with inline data or a complete upload. Does not write or publish anything.",
		Annotations:  readOnly,
		InputSchema:  artifactFormatSchema[agentops.CheckPostInput](""),
		OutputSchema: outputSchema[agentops.CheckPostResult](t.teams, t.local),
	}, t.checkPost)
	mcp.AddTool(s, create, t.createPost)
	mcp.AddTool(s, update, t.updatePost)
	mcp.AddTool(s, &mcp.Tool{
		Name:         "get_artifact",
		Title:        "Get artifact",
		Description:  getDescription,
		Annotations:  readOnly,
		OutputSchema: outputSchema[agentops.PostResult](t.teams, t.local),
	}, t.getPost)
	mcp.AddTool(s, &mcp.Tool{
		Name:         "list_artifacts",
		Title:        "List artifacts",
		Description:  listDescription,
		Annotations:  readOnly,
		InputSchema:  listInput,
		OutputSchema: outputSchema[agentops.ListPostsResult](t.teams, t.local, "items"),
	}, t.listPosts)
	mcp.AddTool(s, &mcp.Tool{
		Name:  "archive_artifact",
		Title: "Archive artifact",
		Description: "Archives one of the user's own artifacts, or restores it with archived false. Use it only when the user asks. " +
			"An archived artifact leaves the library, search and list_artifacts, and nothing else changes: its links, collections, status and version stay as they are, and it can still be read and updated.",
		Annotations:  &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
		OutputSchema: outputSchema[agentops.ArchivePostResult](t.teams, t.local),
	}, t.archivePost)
	visibility := "private or link (Unlisted)"
	if t.local {
		visibility = localOutputVisibility
	} else if t.teams {
		visibility = "private, team or link (Unlisted)"
	}
	groupInput := outputSchema[agentops.ChangeGroupInput](false, false)
	appendDescription(groupInput, "visibility", ": "+visibility)
	groupOutput := outputSchema[agentops.GroupResult](t.teams, t.local, "items")
	groupOutput.Properties["visibility"].Description = visibility
	groupList := outputSchema[agentops.ListGroupsResult](false, false)
	groupList.Properties["items"].Items.Properties["visibility"].Description = visibility
	mcp.AddTool(s, &mcp.Tool{Name: "list_groups", Description: "List readable collections and series, newest update first.", Annotations: readOnly, OutputSchema: groupList}, t.listGroups)
	mcp.AddTool(s, &mcp.Tool{Name: "get_group", Description: "Read a collection or ordered series and its accessible artifacts. Use its version for changes.", Annotations: readOnly, OutputSchema: groupOutput}, t.getGroup)
	mcp.AddTool(s, &mcp.Tool{Name: "change_group", Description: "Create or edit a collection or series. Add appends, move changes a part number, remove detaches, delete removes only the group. Access changes the group alone unless apply_to_all is explicit. Use get_group first except on create.",
		InputSchema: groupInput, OutputSchema: groupOutput,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)}}, t.changeGroup)
	mcp.AddTool(s, &mcp.Tool{
		Name:  "upload_image",
		Title: "Upload image",
		Description: fmt.Sprintf("Uploads a PNG, JPEG, GIF, WebP or self-contained SVG image (max %d MiB decoded) and returns a markdown snippet to paste into an artifact body. ", t.ops.MaxImageBytes()>>20) +
			"SVG supports presentation attributes and declarative SMIL animation, not scripts, author CSS or external resources; see get_artifact_guide. " +
			"Uploading identical content again returns your existing image (SVG is canonicalized). alt is required: describe what the image shows for readers who cannot see it.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, t.uploadImage)
	t.registerFileTools(s, readOnly)
}

type guideIn struct{}

func (t *tools) listGroups(ctx context.Context, req *mcp.CallToolRequest, in agentops.ListGroupsInput) (*mcp.CallToolResult, agentops.ListGroupsResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.ListGroupsResult{}, err
	}
	out, err := t.ops.ListGroups(ctx, c, in)
	return nil, out, err
}

func (t *tools) getGroup(ctx context.Context, req *mcp.CallToolRequest, in agentops.GetGroupInput) (*mcp.CallToolResult, agentops.GroupResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.GroupResult{}, err
	}
	out, err := t.ops.GetGroup(ctx, c, in)
	return nil, out, err
}

func (t *tools) changeGroup(ctx context.Context, req *mcp.CallToolRequest, in agentops.ChangeGroupInput) (*mcp.CallToolResult, agentops.GroupResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.GroupResult{}, err
	}
	out, err := t.ops.ChangeGroup(ctx, c, in)
	return nil, out, err
}

func (t *tools) getGuide(context.Context, *mcp.CallToolRequest, guideIn) (*mcp.CallToolResult, any, error) {
	return textResult(t.ops.GetPostingGuide()), nil, nil
}

func (t *tools) checkPost(ctx context.Context, req *mcp.CallToolRequest, in agentops.CheckPostInput) (*mcp.CallToolResult, agentops.CheckPostResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.CheckPostResult{}, err
	}
	out, err := t.ops.CheckPost(ctx, c, in)
	if err != nil {
		return nil, agentops.CheckPostResult{}, err
	}
	var b strings.Builder
	if out.Valid {
		fmt.Fprintf(&b, "Ready to save %q as %s. Title source: %s.", out.Title, out.Validation.Format, out.Validation.TitleOrigin)
		if metric := out.Validation.Metric; metric != nil {
			if metric.Kind == "dimensions" {
				fmt.Fprintf(&b, " %d × %d pixels.", metric.Width, metric.Height)
			} else {
				fmt.Fprintf(&b, " %d %s.", metric.Value, metricLabel(metric.Kind))
			}
		}
	} else {
		b.WriteString("Content needs fixes before writing.")
	}
	writeFindings(&b, "Errors", out.Errors)
	writeFindings(&b, "Warnings", out.Warnings)
	if out.FileValidation != nil {
		writeFileReceipt(&b, *out.FileValidation)
	} else {
		writeOmittedFindings(&b, out.FindingCount-len(out.Errors)-len(out.Warnings))
	}
	return textResult(b.String()), out, nil
}

func (t *tools) createPost(ctx context.Context, req *mcp.CallToolRequest, in agentops.CreatePostInput) (*mcp.CallToolResult, agentops.PostSummary, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.PostSummary{}, err
	}
	out, err := t.ops.CreatePost(ctx, c, in)
	if err != nil {
		return nil, agentops.PostSummary{}, err
	}
	return textResult(t.writeSummary("Created", out)), out, nil
}

func (t *tools) updatePost(ctx context.Context, req *mcp.CallToolRequest, in agentops.UpdatePostInput) (*mcp.CallToolResult, agentops.PostSummary, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.PostSummary{}, err
	}
	out, err := t.ops.UpdatePost(ctx, c, in)
	if err != nil {
		return nil, agentops.PostSummary{}, err
	}
	return textResult(t.writeSummary("Updated", out)), out, nil
}

func (t *tools) writeSummary(action string, out agentops.PostSummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s", action, t.describe(out))
	fmt.Fprintf(&b, "\nTitle: %q", out.DisplayTitle)
	if out.Validation.TitleOrigin != "" {
		fmt.Fprintf(&b, " (%s)", out.Validation.TitleOrigin)
	}
	switch out.Validation.Source {
	case posts.SourceChecked:
		b.WriteString("\nSource checked.")
	case posts.SourceUnchanged:
		b.WriteString("\nSource unchanged.")
	case posts.SourceMetadataOnly:
		b.WriteString("\nMetadata updated.")
	}
	writeFindings(&b, "Warnings", out.Warnings)
	if out.FileValidation != nil {
		writeFileReceipt(&b, *out.FileValidation)
	} else {
		writeOmittedFindings(&b, out.WarningCount-len(out.Warnings))
	}
	return b.String()
}

func metricLabel(kind string) string {
	if kind == "source_bytes" {
		return "source bytes"
	}
	return kind
}

func writeFindings(b *strings.Builder, label string, findings []markdown.Finding) {
	if len(findings) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s:", label)
	for _, finding := range findings {
		if finding.Line > 0 {
			fmt.Fprintf(b, "\n- %s", finding.String())
		} else {
			fmt.Fprintf(b, "\n- [%s]: %s", finding.Rule, finding.Message)
		}
	}
}

func writeOmittedFindings(b *strings.Builder, omitted int) {
	if omitted > 0 {
		fmt.Fprintf(b, "\n%d additional findings omitted.", omitted)
	}
}

func (t *tools) describe(s agentops.PostSummary) string {
	if t.local {
		return fmt.Sprintf("%s %s %s at version %d: %s", s.Status, s.Format, s.ID, s.Version, s.URL)
	}
	if s.Status == string(posts.StatusDraft) {
		return fmt.Sprintf("draft artifact %s at version %d (only the user can open it; set status \"published\" with update_artifact to publish). Review: %s", s.ID, s.Version, s.AdminURL)
	}
	return fmt.Sprintf("published %s artifact %s at version %d (%s): %s", s.Visibility, s.ID, s.Version, readers(s.Visibility), s.URL)
}

// readers says who may read a published artifact with visibility v.
func readers(v string) string {
	switch v {
	case string(posts.VisibilityLink):
		return "anyone with the link can open it; it is listed nowhere"
	case string(posts.VisibilityTeam):
		return "every member of this team can read it, signed in"
	}
	return "only the user can read it, signed in"
}

func (t *tools) getPost(ctx context.Context, req *mcp.CallToolRequest, in agentops.GetPostInput) (*mcp.CallToolResult, agentops.PostResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.PostResult{}, err
	}
	out, err := t.ops.GetPost(ctx, c, in)
	if err != nil {
		return nil, agentops.PostResult{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Artifact %s, version %d, %s, %s, %s (pass expected_version=%d to update_artifact)\n",
		out.ID, out.Version, out.Status, out.Visibility, out.Format, out.Version)
	if out.URL != "" {
		fmt.Fprintf(&b, "url: %s\n", out.URL)
	}
	fmt.Fprintf(&b, "title: %s\nsummary: %s\npersona: %s (%s)\n",
		out.DisplayTitle, out.Summary, out.Persona.Handle, out.Persona.Name)
	if out.Mine {
		fmt.Fprintf(&b, "author: %s (yours)\n", out.Author)
	} else {
		fmt.Fprintf(&b, "author: %s (read-only: only its author can update it)\n", out.Author)
	}
	if out.ArchivedAt != "" {
		fmt.Fprintf(&b, "archived_at: %s\n", out.ArchivedAt)
	}
	if out.CoverImageURL != "" {
		fmt.Fprintf(&b, "cover_image_url: %s\n", out.CoverImageURL)
	}
	if out.CanonicalURL != "" {
		fmt.Fprintf(&b, "canonical_url: %s\n", out.CanonicalURL)
	}
	if out.File != nil {
		fmt.Fprintf(&b, "file: %s (%d lines, %d bytes)\nsha256: %s\nupdated_at: %s\nUse read_artifact_file with version %d for exact bytes.",
			out.File.Name, out.File.Lines, out.File.SizeBytes, out.File.SHA256, out.UpdatedAt, out.Version)
		return textResult(b.String()), out, nil
	}
	fmt.Fprintf(&b, "updated_at: %s\n\nbody_markdown:\n%s", out.UpdatedAt, out.BodyMarkdown)
	if out.ArtifactHTML != "" {
		fmt.Fprintf(&b, "\n\nartifact_html:\n%s", out.ArtifactHTML)
	}
	return textResult(b.String()), out, nil
}

func (t *tools) listPosts(ctx context.Context, req *mcp.CallToolRequest, in agentops.ListPostsInput) (*mcp.CallToolResult, agentops.ListPostsResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.ListPostsResult{}, err
	}
	out, err := t.ops.ListPosts(ctx, c, in)
	if err != nil {
		return nil, agentops.ListPostsResult{}, err
	}
	var b strings.Builder
	for _, p := range out.Items {
		title := p.DisplayTitle
		deck := ""
		if p.Format == string(posts.FormatSlides) {
			deck = " (slides)"
		}
		by := ""
		if !p.Mine {
			by = " by " + p.Author
		}
		if p.ArchivedAt != "" {
			by += " (archived)"
		}
		fmt.Fprintf(&b, "- %s v%d %s %s @%s %q%s%s\n", p.ID, p.Version, p.Status, p.Visibility, p.Persona.Handle, title, deck, by)
	}
	head := fmt.Sprintf("%d of %d matching artifacts (offset %d)", len(out.Items), out.Total, out.Offset)
	if out.NextOffset > 0 {
		head += fmt.Sprintf("; next page: offset %d", out.NextOffset)
	}
	return textResult(head + "\n" + b.String()), out, nil
}

func (t *tools) archivePost(ctx context.Context, req *mcp.CallToolRequest, in agentops.ArchivePostInput) (*mcp.CallToolResult, agentops.ArchivePostResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.ArchivePostResult{}, err
	}
	out, err := t.ops.ArchivePost(ctx, c, in)
	if err != nil {
		return nil, agentops.ArchivePostResult{}, err
	}
	text := fmt.Sprintf("Archived %q (%s). It stays out of the library and search until restored.", out.DisplayTitle, out.ID)
	if !in.Archived {
		text = fmt.Sprintf("Restored %q (%s) to the library and search.", out.DisplayTitle, out.ID)
	}
	return textResult(text), out, nil
}

type listPersonasIn struct{}

func (t *tools) listPersonas(ctx context.Context, req *mcp.CallToolRequest, _ listPersonasIn) (*mcp.CallToolResult, agentops.ListPersonasResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.ListPersonasResult{}, err
	}
	out, err := t.ops.ListPersonas(ctx, c)
	if err != nil {
		return nil, agentops.ListPersonasResult{}, err
	}
	return textResult(out.Markdown()), out, nil
}

func (t *tools) readPersonas(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, err
	}
	out, err := t.ops.ListPersonas(ctx, c)
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
		URI: req.Params.URI, MIMEType: "text/markdown", Text: out.Markdown(),
	}}}, nil
}

func (t *tools) uploadImage(ctx context.Context, req *mcp.CallToolRequest, in agentops.UploadImageInput) (*mcp.CallToolResult, agentops.UploadImageResult, error) {
	c, err := t.caller(ctx, req.Extra)
	if err != nil {
		return nil, agentops.UploadImageResult{}, err
	}
	out, err := t.ops.UploadImage(ctx, c, in)
	if err != nil {
		return nil, agentops.UploadImageResult{}, err
	}
	text := fmt.Sprintf("Uploaded %s %dx%d (%d bytes). Paste into body_markdown: %s", out.ContentType, out.Width, out.Height, out.SizeBytes, out.Markdown)
	if !out.Created {
		text = "You already uploaded this image; reusing it (alt text unchanged). Paste into body_markdown: " + out.Markdown
	}
	return textResult(text), out, nil
}

func textResult(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}
