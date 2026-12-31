package posts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/design"
	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/store"
)

// Options configures a Service. Zero values use real time and random IDs
// and keep public reads off.
type Options struct {
	Now   func() time.Time
	NewID func() string
	// PublicReads enables GetPublic, the cross-owner read behind public
	// links. Mode wiring decides it: deployed composition sets it; local mode
	// has no public links and leaves it off, so GetPublic is ErrNotFound.
	PublicReads bool
	// Teams allows team visibility and team-wide reads (ADR 0042).
	// Deployed composition sets it from [teams] enabled; local mode leaves
	// it off. Off, only the installation team works and team reads as
	// private: its author alone reads it.
	Teams bool
	// Events, if set, hears of each first publish inside its transaction.
	Events Events
	Blobs  *blob.Store
	Jobs   *jobs.Queue
}

// Events subscribes to post events (ADR 0030). The composition root
// supplies it; nil hears nothing.
type Events interface {
	// FirstPublishedTx runs in the write transaction that first publishes a
	// post (published_at goes from unset to set) by Create, Update or
	// SetStatus; republishing and CreateTx do not call it. It may run again
	// on a transaction retry and must write only through tx (e.g. enqueue
	// jobs); an error rolls the publish back.
	FirstPublishedTx(ctx context.Context, tx *store.WriteTx, e FirstPublished) error
}

// FirstPublished is a post's first publish by its author in its team, with
// the credential (via) that did it.
type FirstPublished struct {
	AuthorID string
	TeamID   string
	Post     Post
	Via      string
}

// Service is the posts API. It is safe for concurrent use.
type Service struct {
	db          *store.DB
	index       SearchIndex
	now         func() time.Time
	newID       func() string
	events      Events
	publicReads bool
	teams       bool
	blobs       *blob.Store
	jobs        *jobs.Queue
}

// Visibilities are the values this service knows, in ADR 0042 order:
// private, team with Options.Teams, link with Options.PublicReads
// (deployed). Filters accept these.
func (s *Service) Visibilities() []Visibility {
	out := []Visibility{VisibilityPrivate}
	if s.teams {
		out = append(out, VisibilityTeam)
	}
	if s.publicReads {
		out = append(out, VisibilityLink)
	}
	return out
}

// SettableVisibilities are the values create, update, SetVisibility and the
// default override accept: Visibilities (team with Options.Teams). Local:
// private only.
func (s *Service) SettableVisibilities() []Visibility { return s.Visibilities() }

func (s *Service) settable(v Visibility) bool { return slices.Contains(s.SettableVisibilities(), v) }

func (s *Service) invalidVisibility() error {
	return invalid("visibility", VisibilityMessage(s.SettableVisibilities()))
}

// NewService returns the posts API on db, searching with index (the
// engine's: NewSQLiteIndex or NewPostgresIndex).
func NewService(db *store.DB, index SearchIndex, opts Options) *Service {
	s := &Service{
		db: db, index: index, now: opts.Now, newID: opts.NewID, events: opts.Events,
		publicReads: opts.PublicReads, teams: opts.Teams, blobs: opts.Blobs, jobs: opts.Jobs,
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.newID == nil {
		s.newID = NewID
	}
	return s
}

var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewID returns a random 12-char lowercase base32 id.
func NewID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return idEncoding.EncodeToString(b[:])[:12]
}

// clock is the current time at the database's precision (microseconds), so
// returned values equal what a later read returns.
func (s *Service) clock() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

// firstPublishedTx tells Events of a first publish in its transaction.
func (s *Service) firstPublishedTx(ctx context.Context, tx *store.WriteTx, first bool, p Post, via string) error {
	if !first || s.events == nil {
		return nil
	}
	if err := s.events.FirstPublishedTx(ctx, tx, FirstPublished{AuthorID: p.AuthorID, TeamID: p.TeamID, Post: p, Via: via}); err != nil {
		return fmt.Errorf("posts: first publish event: %w", err)
	}
	return nil
}

// content is the validated, normalized editable part of a post.
type content struct {
	title, summary, body, artifact, slug, cover, canonical string
	alt                                                    string
	status                                                 Status
	format                                                 Format
	rendered                                               markdown.Rendered
	titleOrigin                                            TitleOrigin
	file                                                   *pendingFile
	screens                                                []design.Screen
}

func (c *content) validateMetadata() error {
	alt, err := normalizeAlt(c.format, c.alt)
	if err != nil {
		return err
	}
	c.alt = alt
	c.summary = strings.TrimSpace(c.summary)
	c.cover = strings.TrimSpace(c.cover)
	c.canonical = strings.TrimSpace(c.canonical)
	if err := checkLen("summary", c.summary, MaxSummaryRunes); err != nil {
		return err
	}
	if err := validateURL("cover_image_url", c.cover, true); err != nil {
		return err
	}
	if err := validateURL("canonical_url", c.canonical, false); err != nil {
		return err
	}
	if !c.status.valid() {
		return invalid("status", "must be draft or published")
	}
	return nil
}

func (c *content) checkCreate(filename string) error {
	if !c.format.valid() {
		return invalid("format", formatMessage)
	}
	c.title = singleLine(c.title)
	if c.title != "" {
		if err := validateTitle(c.title); err != nil {
			c.title = ""
			return err
		}
	}
	if err := ValidateFilename(filename); err != nil {
		return err
	}
	if err := c.validateMetadata(); err != nil {
		return err
	}
	sourceErr := c.checkSource()
	if sourceErr != nil && c.rendered.ErrorCount == 0 {
		return sourceErr
	}
	titleErr := c.selectTitle(filename)
	if sourceErr != nil {
		return sourceErr
	}
	return titleErr
}

func (c *content) checkSource() error {
	if err := c.checkArtifact(); err != nil {
		return err
	}
	return c.checkBody()
}

func (c *content) checkArtifact() error {
	if err := validateArtifact(c.format, c.artifact); err != nil {
		return err
	}
	c.screens = nil
	if c.format == FormatDesign {
		screens, err := design.Parse(c.artifact)
		if err != nil {
			return invalid("artifact_html", err.Error())
		}
		c.screens = screens
	}
	return nil
}

func (c *content) checkBody() error {
	if c.format.isStoredFile() {
		return invalid("file", "supply file for this format")
	}
	if err := validateBody(c.body); err != nil {
		return err
	}
	if c.format != FormatMarkdown && c.format != FormatMermaid {
		if err := markdown.ValidateComponents(c.body); err != nil {
			message := err.Error()
			if len(message) > 512 {
				message = "check component fences against the artifact guide"
			}
			return invalid("body_markdown", message)
		}
	}
	r, err := render(c.format, c.body)
	if err != nil {
		return fmt.Errorf("posts: %w", err)
	}
	if r.TooLarge {
		return invalid("body_markdown", fmt.Sprintf("renders to too much HTML: keep it under %d MB and its tables under %d cells in total, counting empty cells", markdown.MaxHTMLBytes>>20, markdown.MaxTableCells))
	}
	c.rendered = r
	if c.format == FormatMarkdown || c.format == FormatMermaid {
		if r.ErrorCount > 0 {
			return invalid("body_markdown", sourceError(c.format, r))
		}
	}
	if c.format == FormatSlides {
		if r.Slides == 0 {
			return invalid("body_markdown", "slides need at least one non-empty slide")
		}
		if r.Slides > MaxSlides {
			return invalid("body_markdown", fmt.Sprintf("must have at most %d slides, found %d (slides are separated by --- on its own line)", MaxSlides, r.Slides))
		}
	}
	return nil
}

// render renders a body in its format.
func render(f Format, body string) (markdown.Rendered, error) {
	switch f {
	case FormatSlides:
		return markdown.RenderSlides(body)
	case FormatMermaid:
		return markdown.RenderMermaid(body)
	case FormatMarkdown:
		return markdown.RenderMarkdown(body, false)
	default:
		return markdown.Render(body)
	}
}

func sourceError(format Format, r markdown.Rendered) string {
	var b strings.Builder
	label := "errors"
	if r.ErrorCount == 1 {
		label = "error"
	}
	fmt.Fprintf(&b, "%d %s (format %s):", r.ErrorCount, label, format)
	for _, f := range r.Findings {
		if f.Severity == markdown.Error {
			fmt.Fprintf(&b, "\n- %s", f)
		}
	}
	return b.String()
}

// Create validates and stores a new post by the actor in its team as one of
// the actor's active personas. An actor who is not an enabled member of the
// team gets ErrNotFound.
func (s *Service) Create(ctx context.Context, in CreateInput) (Post, error) {
	c, err := s.prepareCreate(&in)
	if err != nil {
		return Post{}, err
	}
	return s.create(ctx, in, c)
}

func (s *Service) create(ctx context.Context, in CreateInput, c content) (Post, error) {
	now, id := s.clock(), s.newID()
	var out Post
	err := s.fileWriteTx(ctx, in.Actor, c.file, &out, func(tx *store.WriteTx) error {
		var err error
		out, err = s.createPost(ctx, tx, in, c, now, id)
		if err != nil {
			return err
		}
		return s.firstPublishedTx(ctx, tx, out.IsPublished(), out, in.Via)
	})
	if err != nil {
		return Post{}, err
	}
	return out, nil
}

// CreateTx creates a post and its first revision within the caller's write
// transaction on this service's database. Bootstrap uses it for quiet writes
// without first-publish events.
func (s *Service) CreateTx(ctx context.Context, tx *store.WriteTx, in CreateInput) (Post, error) {
	c, err := s.prepareCreate(&in)
	if err != nil {
		return Post{}, err
	}
	return s.createPost(ctx, tx, in, c, s.clock(), s.newID())
}

func (s *Service) prepareCreate(in *CreateInput) (content, error) {
	if err := requireActor(in.Actor); err != nil {
		return content{}, err
	}
	via, err := normalizeVia(in.Via)
	if err != nil {
		return content{}, err
	}
	in.Via = via
	c := content{
		title: in.Title, summary: in.Summary, alt: in.AltText, body: in.BodyMarkdown, artifact: in.ArtifactHTML,
		cover: in.CoverImageURL, canonical: in.CanonicalURL, status: in.Status, format: in.Format,
	}
	if c.status == "" {
		c.status = StatusPublished
	}
	if c.format == "" {
		c.format = FormatPage
	}
	if err := c.checkCreate(in.Filename); err != nil {
		return content{}, err
	}
	if in.Visibility != "" && !s.settable(in.Visibility) {
		return content{}, s.invalidVisibility()
	}
	c.slug = slugify(in.Slug)
	if c.slug == "" {
		c.slug = deriveSlug(c.title, c.rendered.Text)
	}
	return c, nil
}

func (s *Service) createPost(ctx context.Context, tx *store.WriteTx, in CreateInput, c content, now time.Time, id string) (Post, error) {
	if err := requireMember(ctx, tx, s.teams, in.Actor); err != nil {
		return Post{}, err
	}
	var publishedAt time.Time
	if c.status == StatusPublished {
		publishedAt = now
	}
	personaID, err := activePersonaID(ctx, tx, in.Actor.UserID, "persona", normalizeHandle(in.Persona))
	if err != nil {
		return Post{}, err
	}
	visibility := in.Visibility
	if visibility == "" {
		if visibility, err = s.defaultVisibility(ctx, tx, in.Actor); err != nil {
			return Post{}, err
		}
	}
	var sourceID any
	if c.file != nil {
		if err := s.attachFile(ctx, tx, id, c.slug, c.file); err != nil {
			return Post{}, err
		}
		sourceID = c.file.id
	}
	var seq int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO posts (id, user_id, persona_id, slug, title, summary, body_markdown, body_html, body_text,
			render_version, cover_image_url, canonical_url, status, visibility, version, word_count,
			created_at, updated_at, published_at, format, artifact_html, team_id, file_source_id, alt_text, screen_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, 1, $15, $16, $16, $17, $18, $19, $20, $21, $22, $23)
		RETURNING seq`,
		id, in.Actor.UserID, personaID, c.slug, c.title, c.summary, c.body, c.rendered.HTML, c.rendered.Text,
		markdown.Version, c.cover, c.canonical, string(c.status), string(visibility), c.rendered.Words,
		s.db.TimeArg(now), s.db.TimeArg(publishedAt), string(c.format), c.artifact, in.Actor.TeamID, sourceID, c.alt, len(c.screens)).Scan(&seq)
	if err != nil {
		return Post{}, fmt.Errorf("posts: insert: %w", err)
	}
	if err := s.index.IndexTx(ctx, tx, seq); err != nil {
		return Post{}, err
	}
	out, err := s.getPost(ctx, tx, in.Actor, id)
	if err != nil {
		return Post{}, err
	}
	if err := s.insertRevision(ctx, tx, out, "created", in.Via, now); err != nil {
		return Post{}, err
	}
	if c.file == nil {
		out.setValidation(c, SourceChecked, createVerifiedFields)
	}
	return out, nil
}

// Update applies the non-nil fields of in to the actor's own artifact in a
// shipped format. Stored file artifacts accept metadata changes here.
func (s *Service) Update(ctx context.Context, in UpdateInput) (Post, error) {
	return s.update(ctx, in, false, nil)
}

func (s *Service) update(ctx context.Context, in UpdateInput, fileWrite bool, file *pendingFile) (Post, error) {
	if err := requireActor(in.Actor); err != nil {
		return Post{}, err
	}
	if in.ExpectedVersion < 0 {
		return Post{}, invalid("expected_version", "must not be negative")
	}
	if file == nil && in.Persona == nil && in.Title == nil && in.Summary == nil && in.AltText == nil && in.BodyMarkdown == nil && in.Slug == nil &&
		in.CoverImageURL == nil && in.CanonicalURL == nil && in.Status == nil && in.Visibility == nil &&
		in.Format == nil && in.ArtifactHTML == nil {
		return Post{}, invalid("update", "nothing to update")
	}
	if in.Visibility != nil && !s.settable(*in.Visibility) {
		return Post{}, s.invalidVisibility()
	}
	note := singleLine(in.EditNote)
	if err := checkLen("edit_note", note, MaxEditNoteRunes); err != nil {
		return Post{}, err
	}
	via, err := normalizeVia(in.Via)
	if err != nil {
		return Post{}, err
	}
	now := s.clock()
	var out Post
	load := s.getActivePost
	if fileWrite {
		load = s.getPost
	}
	err = s.fileWriteTx(ctx, in.Actor, file, &out, func(tx *store.WriteTx) error {
		first := false
		cur, err := load(ctx, tx, in.Actor, in.ID)
		if err != nil {
			return err
		}
		storedFile := cur.Format.isStoredFile()
		if fileWrite && !storedFile {
			return ErrNotFound
		}
		if storedFile {
			if !fileWrite {
				if err := validateFileUpdate(in); err != nil {
					return err
				}
			}
			if file != nil && file.Format != cur.Format {
				return invalid("format", "replace a file with the same format")
			}
		}
		if err := expectVersion(cur.ID, cur.Version, in.ExpectedVersion); err != nil {
			return err
		}
		var renderVersion int
		var personaID, seq int64
		err = tx.QueryRowContext(ctx, `SELECT render_version, persona_id, seq FROM posts WHERE id = $1`, cur.ID).Scan(&renderVersion, &personaID, &seq)
		if err != nil {
			return fmt.Errorf("posts: read render version: %w", err)
		}
		// Keeping the current persona is allowed even if it was archived since.
		if in.Persona != nil {
			if h := normalizeHandle(*in.Persona); h != cur.Persona.Handle {
				if personaID, err = activePersonaID(ctx, tx, in.Actor.UserID, "persona", h); err != nil {
					return err
				}
			}
		}

		c := content{
			title: cur.Title, summary: cur.Summary, body: cur.BodyMarkdown, artifact: cur.ArtifactHTML, slug: cur.Slug,
			cover: cur.CoverImageURL, canonical: cur.CanonicalURL, status: cur.Status, format: cur.Format, alt: cur.AltText,
		}
		if in.Title != nil {
			c.title = singleLine(*in.Title)
			if c.title == "" {
				return invalid("title", "supply a nonempty title or omit the field to keep the current title")
			}
			if err := validateTitle(c.title); err != nil {
				return err
			}
		}
		set(&c.summary, in.Summary)
		set(&c.alt, in.AltText)
		set(&c.body, in.BodyMarkdown)
		set(&c.artifact, in.ArtifactHTML)
		set(&c.cover, in.CoverImageURL)
		set(&c.canonical, in.CanonicalURL)
		set(&c.status, in.Status)
		set(&c.format, in.Format)
		if !storedFile && !c.format.valid() {
			return invalid("format", formatMessage)
		}
		if err := c.validateMetadata(); err != nil {
			return err
		}
		bodyChanged := c.body != cur.BodyMarkdown
		formatChanged := c.format != cur.Format
		checkBody := bodyChanged || formatChanged
		checkDocument := c.artifact != cur.ArtifactHTML || formatChanged
		source := SourceMetadataOnly
		if in.BodyMarkdown != nil || in.ArtifactHTML != nil || in.Format != nil {
			source = SourceUnchanged
		}
		if checkBody || checkDocument {
			source = SourceChecked
		}
		screenCount := cur.screenCount
		if checkDocument {
			if err := c.checkArtifact(); err != nil {
				return err
			}
			screenCount = len(c.screens)
		}
		if checkBody {
			if err := c.checkBody(); err != nil {
				return err
			}
			renderVersion = markdown.Version
		} else {
			c.rendered.HTML, c.rendered.Text, c.rendered.Words = cur.BodyHTML, cur.BodyText, cur.WordCount
		}
		if in.Slug != nil {
			raw := strings.TrimSpace(*in.Slug)
			c.slug = slugify(raw)
			if in.PreserveSlug {
				if err := checkLen("slug", raw, MaxSlugLen); err != nil {
					return err
				}
				if raw != "" && c.slug == "" {
					return invalid("slug", "use at least one ASCII letter or digit, or clear it to generate an address")
				}
			}
			if c.slug == "" {
				c.slug = deriveSlug(c.title, c.rendered.Text)
			}
		} else if !in.PreserveSlug && (c.title != cur.Title || (c.title == "" && bodyChanged)) {
			c.slug = deriveSlug(c.title, c.rendered.Text)
		}
		if file == nil && source == SourceMetadataOnly && in.Persona == nil && in.Status == nil && in.Visibility == nil && note == "" &&
			c.title == cur.Title && c.summary == cur.Summary && c.cover == cur.CoverImageURL &&
			c.canonical == cur.CanonicalURL && c.slug == cur.Slug && c.alt == cur.AltText {
			out = cur
			if !storedFile {
				out.setValidation(c, source, updateVerifiedFields(in, false, false))
			}
			return nil
		}
		publishedAt := cur.PublishedAt
		if c.status == StatusPublished && publishedAt.IsZero() {
			publishedAt, first = now, true
		}
		visibility := cur.Visibility
		set(&visibility, in.Visibility)

		var sourceID any
		if file != nil {
			if err := s.attachFile(ctx, tx, cur.ID, c.slug, file); err != nil {
				return err
			}
			sourceID = file.id
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE posts SET slug = $1, title = $2, summary = $3, body_markdown = $4, body_html = $5, body_text = $6,
				render_version = $7, cover_image_url = $8, canonical_url = $9, status = $10, visibility = $11,
				version = version + 1, word_count = $12, updated_at = $13, published_at = $14, persona_id = $15,
				format = $16, artifact_html = $17, file_source_id = COALESCE($18, file_source_id), alt_text = $19,
				screen_count = $20
			WHERE id = $21`,
			c.slug, c.title, c.summary, c.body, c.rendered.HTML, c.rendered.Text,
			renderVersion, c.cover, c.canonical, string(c.status), string(visibility),
			c.rendered.Words, s.db.TimeArg(now), s.db.TimeArg(publishedAt), personaID, string(c.format), c.artifact, sourceID,
			c.alt, screenCount, cur.ID)
		if err != nil {
			return fmt.Errorf("posts: update: %w", err)
		}
		if err := s.index.IndexTx(ctx, tx, seq); err != nil {
			return err
		}
		if out, err = s.getPost(ctx, tx, in.Actor, cur.ID); err != nil {
			return err
		}
		if err := s.insertRevision(ctx, tx, out, note, via, now); err != nil {
			return err
		}
		if !storedFile {
			out.setValidation(c, source, updateVerifiedFields(in, checkBody, checkDocument))
		}
		return s.firstPublishedTx(ctx, tx, first, out, via)
	})
	if err != nil {
		return Post{}, err
	}
	return out, nil
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

// SetStatus publishes or unpublishes the actor's own post. Setting the
// current status is a no-op. via is recorded on the revision.
func (s *Service) SetStatus(ctx context.Context, a Actor, id string, status Status, via string) (Post, error) {
	if err := requireActor(a); err != nil {
		return Post{}, err
	}
	if !status.valid() {
		return Post{}, invalid("status", "must be draft or published")
	}
	via, err := normalizeVia(via)
	if err != nil {
		return Post{}, err
	}
	now := s.clock()
	var out Post
	err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
		first := false
		cur, err := s.getActivePost(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if cur.Status == status {
			out = cur
			return nil
		}
		publishedAt := cur.PublishedAt
		if status == StatusPublished && publishedAt.IsZero() {
			publishedAt, first = now, true
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE posts SET status = $1, version = version + 1, updated_at = $2, published_at = $3
			WHERE id = $4`,
			string(status), s.db.TimeArg(now), s.db.TimeArg(publishedAt), cur.ID)
		if err != nil {
			return fmt.Errorf("posts: set status: %w", err)
		}
		if out, err = s.getPost(ctx, tx, a, id); err != nil {
			return err
		}
		if err := s.insertRevision(ctx, tx, out, "status: "+string(status), via, now); err != nil {
			return err
		}
		return s.firstPublishedTx(ctx, tx, first, out, via)
	})
	if err != nil {
		return Post{}, err
	}
	return out, nil
}

// SetVisibility sets the visibility of the actor's own post to one of
// SettableVisibilities (local: private only). Setting the current
// visibility is a no-op. via is recorded on the revision.
func (s *Service) SetVisibility(ctx context.Context, a Actor, id string, visibility Visibility, via string) (Post, error) {
	if err := requireActor(a); err != nil {
		return Post{}, err
	}
	if !s.settable(visibility) {
		return Post{}, s.invalidVisibility()
	}
	via, err := normalizeVia(via)
	if err != nil {
		return Post{}, err
	}
	now := s.clock()
	var out Post
	err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
		var err error
		out, err = s.setVisibilityTx(ctx, tx, a, id, visibility, via, now)
		return err
	})
	if err != nil {
		return Post{}, err
	}
	return out, nil
}

func (s *Service) setVisibilityTx(ctx context.Context, tx *store.WriteTx, a Actor, id string, visibility Visibility, via string, now time.Time) (Post, error) {
	cur, err := s.getActivePost(ctx, tx, a, id)
	if err != nil {
		return Post{}, err
	}
	if cur.Visibility == visibility {
		return cur, nil
	}
	_, err = tx.ExecContext(ctx, `
			UPDATE posts SET visibility = $1, version = version + 1, updated_at = $2
			WHERE id = $3`,
		string(visibility), s.db.TimeArg(now), cur.ID)
	if err != nil {
		return Post{}, fmt.Errorf("posts: set visibility: %w", err)
	}
	out, err := s.getPost(ctx, tx, a, id)
	if err != nil {
		return Post{}, err
	}
	return out, s.insertRevision(ctx, tx, out, "visibility: "+string(visibility), via, now)
}

// SetArchived archives or restores a post the actor can read in its team
// (ADR 0065), for its author or an admin of the team. Anyone else gets
// ErrNotFound. It changes neither the version nor the update time and records
// no revision, so a restored post returns to its place. Repeating it is a
// no-op.
func (s *Service) SetArchived(ctx context.Context, a Actor, id string, archived bool) (Post, error) {
	if err := requireActor(a); err != nil {
		return Post{}, err
	}
	now := s.clock()
	var out Post
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		p, err := s.getReadable(ctx, tx, a.UserID, id)
		if err != nil {
			return err
		}
		if p.TeamID != a.TeamID {
			return ErrNotFound
		}
		if p.AuthorID != a.UserID {
			if err := s.requireTeamAdmin(ctx, tx, a); err != nil {
				return err
			}
		}
		if p.IsArchived() != archived {
			var at any
			p.ArchivedAt = time.Time{}
			if archived {
				at, p.ArchivedAt = s.db.TimeArg(now), now
			}
			if _, err := tx.ExecContext(ctx, `UPDATE posts SET archived_at = $1 WHERE id = $2`, at, p.ID); err != nil {
				return fmt.Errorf("posts: set archived: %w", err)
			}
		}
		out = p
		return nil
	})
	return out, err
}

// Delete removes a post in the actor's team, with its revisions and search
// document, when the actor wrote it or is an admin of the team. Anyone else
// gets ErrNotFound.
func (s *Service) Delete(ctx context.Context, a Actor, id string) error {
	return s.delete(ctx, a, id, activeFormat("p"))
}

// DeleteFile follows the same author or team-admin rule as Delete.
func (s *Service) DeleteFile(ctx context.Context, a Actor, id string) error {
	return s.delete(ctx, a, id, "p.file_source_id IS NOT NULL")
}

func (s *Service) delete(ctx context.Context, a Actor, id, formatCondition string) error {
	if err := requireActor(a); err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *store.WriteTx) error {
		var ar args
		u := ar.add(a.UserID)
		where := []string{"p.id = " + ar.add(id), "p.team_id = " + ar.add(a.TeamID), memberOf("p.team_id", u), formatCondition,
			"(p.user_id = " + u + " OR EXISTS (SELECT 1 FROM team_members ta WHERE ta.team_id = p.team_id AND ta.user_id = " +
				u + " AND ta.role = " + ar.add(store.TeamRoleAdmin) + "))"}
		if !s.teams {
			where = append(where, "p.team_id = "+installationTeam)
		}
		var seq int64
		err := tx.QueryRowContext(ctx, `SELECT p.seq FROM posts p WHERE `+strings.Join(where, " AND "), ar...).Scan(&seq)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("posts: lookup: %w", err)
		}
		if err := s.index.RemoveTx(ctx, tx, seq); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM posts WHERE seq = $1`, seq); err != nil {
			return fmt.Errorf("posts: delete: %w", err)
		}
		return nil
	})
}

// DeletePrivateByAuthor deletes, for an admin of a.TeamID, every post of
// authorID in that team the team cannot read (private or draft), with
// revisions and search documents, and returns how many. Anyone else gets
// ErrNotFound.
func (s *Service) DeletePrivateByAuthor(ctx context.Context, a Actor, authorID string) (int, error) {
	if err := checkPrivateByAuthor(a, authorID); err != nil {
		return 0, err
	}
	var n int
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		var err error
		n, err = s.deletePrivateByAuthor(ctx, tx, a, authorID)
		return err
	})
	return n, err
}

// DeletePrivateByAuthorTx is DeletePrivateByAuthor inside the caller's write
// transaction on this service's database.
func (s *Service) DeletePrivateByAuthorTx(ctx context.Context, tx *store.WriteTx, a Actor, authorID string) (int, error) {
	if err := checkPrivateByAuthor(a, authorID); err != nil {
		return 0, err
	}
	return s.deletePrivateByAuthor(ctx, tx, a, authorID)
}

// PrivateCountByAuthor counts, for an admin of a.TeamID, the posts of
// authorID in that team the team cannot read (private or draft). Anyone
// else gets ErrNotFound.
func (s *Service) PrivateCountByAuthor(ctx context.Context, a Actor, authorID string) (int, error) {
	if err := checkPrivateByAuthor(a, authorID); err != nil {
		return 0, err
	}
	if err := s.requireTeamAdmin(ctx, s.db.Read, a); err != nil {
		return 0, err
	}
	var n int
	if err := s.db.Read.QueryRowContext(ctx, `SELECT count(*) FROM posts WHERE team_id = $1 AND user_id = $2
		AND (visibility = 'private' OR status = 'draft') AND `+activeFormat("posts"), a.TeamID, authorID).Scan(&n); err != nil {
		return 0, fmt.Errorf("posts: count private: %w", err)
	}
	return n, nil
}

func checkPrivateByAuthor(a Actor, authorID string) error {
	if err := requireActor(a); err != nil {
		return err
	}
	if authorID == "" {
		return invalid("author", "required")
	}
	return nil
}

// requireTeamAdmin returns ErrNotFound unless a.UserID is an enabled admin
// of a.TeamID (and, with teams off, it is the installation team).
func (s *Service) requireTeamAdmin(ctx context.Context, q querier, a Actor) error {
	query := `SELECT count(*) FROM team_members tm JOIN users mu ON mu.id = tm.user_id AND mu.disabled_at IS NULL
		WHERE tm.team_id = $1 AND tm.user_id = $2 AND tm.role = $3`
	if !s.teams {
		query += ` AND tm.team_id = ` + installationTeam
	}
	var n int
	if err := q.QueryRowContext(ctx, query, a.TeamID, a.UserID, store.TeamRoleAdmin).Scan(&n); err != nil {
		return fmt.Errorf("posts: check team admin: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) deletePrivateByAuthor(ctx context.Context, tx *store.WriteTx, a Actor, authorID string) (int, error) {
	if err := s.requireTeamAdmin(ctx, tx, a); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT seq FROM posts WHERE team_id = $1 AND user_id = $2
		AND (visibility = 'private' OR status = 'draft')`, a.TeamID, authorID)
	if err != nil {
		return 0, fmt.Errorf("posts: query private: %w", err)
	}
	var seqs []int64
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			rows.Close()
			return 0, fmt.Errorf("posts: scan private: %w", err)
		}
		seqs = append(seqs, seq)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("posts: private rows: %w", err)
	}
	if len(seqs) == 0 {
		return 0, nil
	}
	if err := s.index.RemoveTx(ctx, tx, seqs...); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM posts WHERE seq IN (`+s.db.Int64Set("$1")+`)`, store.Int64SetArg(seqs)); err != nil {
		return 0, fmt.Errorf("posts: delete private: %w", err)
	}
	return len(seqs), nil
}

const rerenderBatch = 100

// RerenderStale re-renders posts of every owner rendered by an older
// markdown.Version and returns how many were updated. It does not bump post
// versions.
func (s *Service) RerenderStale(ctx context.Context) (int, error) {
	total := 0
	for {
		n, err := s.rerenderBatch(ctx)
		total += n
		if err != nil {
			return total, err
		}
		if n < rerenderBatch {
			return total, nil
		}
	}
}

func (s *Service) rerenderBatch(ctx context.Context) (int, error) {
	n := 0
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		type stale struct {
			seq    int64
			body   string
			format Format
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT seq, body_markdown, format
			FROM posts p WHERE render_version < $1 AND `+bodyIndexedFormat("p")+` ORDER BY seq LIMIT $2`,
			markdown.Version, rerenderBatch)
		if err != nil {
			return fmt.Errorf("posts: query stale: %w", err)
		}
		var batch []stale
		for rows.Next() {
			var st stale
			if err := rows.Scan(&st.seq, &st.body, &st.format); err != nil {
				rows.Close()
				return fmt.Errorf("posts: scan stale: %w", err)
			}
			batch = append(batch, st)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("posts: stale rows: %w", err)
		}
		for _, st := range batch {
			r, err := render(st.format, st.body)
			if err != nil {
				return fmt.Errorf("posts: rerender: %w", err)
			}
			_, err = tx.ExecContext(ctx,
				`UPDATE posts SET body_html = $1, body_text = $2, word_count = $3, render_version = $4 WHERE seq = $5`,
				r.HTML, r.Text, r.Words, markdown.Version, st.seq)
			if err != nil {
				return fmt.Errorf("posts: store rerender: %w", err)
			}
			if err := s.index.IndexTx(ctx, tx, st.seq); err != nil {
				return err
			}
		}
		n = len(batch)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
