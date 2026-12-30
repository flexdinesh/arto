package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/posts"
)

type metadataFields struct {
	Title, Summary, Cover, Canonical, Slug, Alt string
}

type metadataPage struct {
	base
	Post          posts.Post
	Fields        metadataFields
	Errors        map[string]string
	Conflict      bool
	TitleRequired bool
	CoverEligible bool
	Action        string
	DetailsURL    string
	MaxTitle      int
	MaxSummary    int
	MaxSlug       int
}

func (v postView) MetadataURL() string {
	return v.FromLibrary("/p/" + v.Post.ID + "/metadata/edit")
}

func storedMetadata(p posts.Post) metadataFields {
	return metadataFields{p.Title, p.Summary, p.CoverImageURL, p.CanonicalURL, p.Slug, p.AltText}
}

func (h *Handler) editMetadata(w http.ResponseWriter, r *http.Request, ownerID string) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	p, _, err := h.authored(r.Context(), ownerID, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.renderReact(w, r, h.documentBase("Edit metadata · "+label(p), ""))
}

// metadataEdit reads the form or, for a POST, saves it: version check,
// reconciliation with a newer version and the return path.
func (h *Handler) metadataEdit(w http.ResponseWriter, r *http.Request, ownerID string) (metadataPage, int, error) {
	id := r.PathValue("id")
	if !validID(id) {
		return metadataPage{}, 0, posts.ErrNotFound
	}
	p, actor, err := h.authored(r.Context(), ownerID, id)
	if err != nil {
		return metadataPage{}, 0, err
	}
	if r.Method != http.MethodPost {
		return h.metadataView(r, p, storedMetadata(p)), http.StatusOK, nil
	}

	// Both URLs can be 2 KiB before form encoding, in addition to the text.
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		return metadataPage{}, http.StatusBadRequest, nil
	}
	formatField := "cover_image_url"
	if p.Format == posts.FormatImage {
		formatField = "alt_text"
	}
	for _, field := range []string{"expected_version", "title", "summary", "canonical_url", "slug", formatField} {
		if len(r.PostForm[field]) != 1 {
			return metadataPage{}, http.StatusBadRequest, nil
		}
	}
	version, err := strconv.Atoi(r.PostForm.Get("expected_version"))
	if err != nil || version < 1 {
		return metadataPage{}, http.StatusBadRequest, nil
	}
	form := metadataFields{
		Title: r.PostForm.Get("title"), Summary: formNewlines(r.PostForm.Get("summary")),
		Cover: r.PostForm.Get("cover_image_url"), Canonical: r.PostForm.Get("canonical_url"),
		Slug: r.PostForm.Get("slug"), Alt: formNewlines(r.PostForm.Get("alt_text")),
	}
	summary := form.Summary
	if summary == formNewlines(p.Summary) {
		summary = p.Summary
	}
	in := posts.UpdateInput{
		ID: id, Actor: actor, ExpectedVersion: version, Via: via, PreserveSlug: true,
		Summary: &summary, CanonicalURL: &form.Canonical,
	}
	if p.Format == posts.FormatImage {
		in.AltText = &form.Alt
	} else {
		in.CoverImageURL = &form.Cover
	}
	if strings.TrimSpace(p.Title) != "" || strings.TrimSpace(form.Title) != "" {
		in.Title = &form.Title
	}
	if strings.TrimSpace(form.Slug) != p.Slug {
		in.Slug = &form.Slug
	}
	updated, err := h.posts.Update(r.Context(), in)
	var invalid *posts.ValidationError
	switch {
	case errors.Is(err, posts.ErrConflict):
		current, actor, err := h.authored(r.Context(), ownerID, id)
		if err != nil {
			return metadataPage{}, 0, err
		}
		previous, err := h.posts.Revision(r.Context(), actor, id, version)
		if err != nil && !errors.Is(err, posts.ErrNotFound) {
			return metadataPage{}, 0, err
		}
		if previous.Version != 0 {
			form.useCurrentForUntouched(previous, current)
		}
		v := h.metadataView(r, current, form)
		v.Conflict = true
		return v, http.StatusConflict, nil
	case errors.As(err, &invalid):
		v := h.metadataView(r, p, form)
		v.Errors = map[string]string{invalid.Field: invalid.Message}
		return v, http.StatusUnprocessableEntity, nil
	case err != nil:
		return metadataPage{}, 0, err
	default:
		code := noticeMetadataSaved
		if updated.Version == version {
			code = noticeMetadataUnchanged
		}
		h.setFlash(w, flash{Code: code})
		home := h.postHome(r, updated)
		v := postView{Path: postURL(updated), base: base{Home: home, LibraryURL: libraryReturn(r, home)}}
		return metadataPage{DetailsURL: v.URL("details")}, http.StatusSeeOther, nil
	}
}

func formNewlines(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// A retry keeps entered text and adopts the latest value for any field the
// form left alone. The author gets to review those values before saving.
func (f *metadataFields) useCurrentForUntouched(old posts.Revision, current posts.Post) {
	if f.Title == old.Title {
		f.Title = current.Title
	}
	if f.Summary == formNewlines(old.Summary) {
		f.Summary = current.Summary
	}
	if f.Alt == formNewlines(old.AltText) {
		f.Alt = current.AltText
	}
	if old.MetadataRecorded {
		if f.Cover == old.CoverImageURL {
			f.Cover = current.CoverImageURL
		}
		if f.Canonical == old.CanonicalURL {
			f.Canonical = current.CanonicalURL
		}
		if strings.TrimSpace(f.Slug) == old.Slug {
			f.Slug = current.Slug
		}
	}
}

func (h *Handler) metadataView(r *http.Request, p posts.Post, form metadataFields) metadataPage {
	home := h.postHome(r, p)
	b := base{Home: home, LibraryURL: libraryReturn(r, home)}
	v := postView{base: b, Post: p, Path: postURL(p)}
	_, coverEligible := linkpreview.CoverImage(h.preview(), form.Cover)
	return metadataPage{
		base: b, Post: p, Fields: form,
		TitleRequired: strings.TrimSpace(p.Title) != "",
		CoverEligible: coverEligible, Action: v.MetadataURL(), DetailsURL: v.URL("details") + "#edit-metadata",
		MaxTitle: posts.MaxTitleRunes, MaxSummary: posts.MaxSummaryRunes, MaxSlug: posts.MaxSlugLen,
	}
}
