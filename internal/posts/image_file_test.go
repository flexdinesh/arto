package posts_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestImageArtifactLifecycleAndMetadataSearch(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		author := env.Owner(t, "author", "Author")
		reader := env.Owner(t, "reader", "Reader")
		a, member := env.Actor(author.ID), env.Actor(reader.ID)
		env.Persona(t, author.ID, "imagewriter", "DiagramOperator")
		const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="152" height="75"><text x="0" y="20">payloadglyphmarker</text></svg>`
		source := svg
		file := posts.FileSource{Name: "originalbasename.svg", Text: &source}
		const alt = "Bars showing altsearchmarker"
		validate := posts.FormatImage.FileValidator()
		check := posts.CheckInput{Format: posts.FormatImage, AltText: "  Bars showing\n altsearchmarker   ", Summary: "imagesummarymarker"}
		preflight, err := env.Posts.CheckFile(ctx, a, check, file, validate)
		if err != nil || !preflight.Valid || preflight.Title != "originalbasename.svg" ||
			preflight.ByteCount != int64(len(svg)) || preflight.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(svg))) ||
			preflight.Stats.MIME != "image/svg+xml" || preflight.Stats.Width == nil || *preflight.Stats.Width != 152 ||
			preflight.Stats.Height == nil || *preflight.Stats.Height != 75 || preflight.Stats.Frames != nil ||
			preflight.Stats.Animated == nil || *preflight.Stats.Animated || len(preflight.Warnings) != 1 ||
			preflight.Warnings[0].Code != "original_metadata" {
			t.Fatalf("preflight = %+v, %v", preflight, err)
		}
		for key, err := range env.Blobs.List(ctx, "artifact-files/") {
			t.Fatalf("preflight created permanent blob %q, %v", key.Key, err)
		}
		stats, err := env.Posts.Stats(ctx, a, posts.ScopeMine)
		if err != nil || stats.Posts != 0 {
			t.Fatalf("preflight wrote metadata: %+v, %v", stats, err)
		}
		in := posts.CreateInput{Actor: a, Persona: "imagewriter", Format: posts.FormatImage,
			AltText: check.AltText, Summary: check.Summary, Visibility: posts.VisibilityTeam}
		bad := file
		bad.Name = "misleading.jpg"
		if _, err := env.Posts.CreateArtifactFile(ctx, in, bad, validate); err == nil {
			t.Fatal("accepted incorrect extension")
		}
		commit, err := env.Posts.CreateArtifactFile(ctx, in, file, validate)
		if err != nil || commit.Version != 1 || commit.Validation == nil || commit.Validation.SHA256 != preflight.SHA256 ||
			commit.Metadata == nil || commit.Metadata.AltText != alt || commit.Metadata.File.MIME != "image/svg+xml" ||
			commit.Metadata.Metric == nil || commit.Metadata.Metric.Width != 152 {
			t.Fatalf("commit = %+v, %v", commit, err)
		}
		id := commit.ID
		search := func(actor posts.Actor, q string, want int) {
			t.Helper()
			hits, err := env.Posts.Search(ctx, posts.SearchQuery{Actor: actor, Scope: posts.ScopeTeam, Q: q})
			if err != nil || len(hits.Hits) != want {
				t.Fatalf("search %q: %+v, %v", q, hits, err)
			}
			for _, hit := range hits.Hits {
				if hit.ID != id || hit.Snippet != "" || hit.Format != posts.FormatImage || hit.File == nil ||
					hit.BodyMarkdown != "" || hit.BodyText != "" || hit.BodyHTML != "" {
					t.Fatalf("image search result = %+v", hit)
				}
			}
		}
		search(member, "payloadglyphmarker", 0)
		search(member, "altsearchmarker", 0)
		search(member, "imagesummarymarker", 1)
		search(member, "imagewriter", 1)
		search(member, "DiagramOperator", 1)
		search(member, "originalbasename", 1)
		search(posts.Actor{UserID: reader.ID, TeamID: "foreign"}, "originalbasename", 0)
		stats, err = env.Posts.Stats(ctx, member, posts.ScopeTeam)
		if err != nil || stats.Posts != 1 || stats.Image != 1 {
			t.Fatalf("image counts = %+v, %v", stats, err)
		}
		list, err := env.Posts.ListMetadata(ctx, posts.AdminQuery{Actor: member, Scope: posts.ScopeTeam, Format: "image"})
		if err != nil || len(list.Posts) != 1 || list.Posts[0].AltText != alt {
			t.Fatalf("image list = %+v, %v", list, err)
		}
		original, err := env.Posts.ReadArtifactFile(ctx, member, id, 1, int64(len(svg)-5), 16)
		if err != nil || !original.EOF || original.SHA256 != preflight.SHA256 ||
			original.DataBase64 != base64.StdEncoding.EncodeToString([]byte(svg[len(svg)-5:])) {
			t.Fatalf("final source range = %+v, %v", original, err)
		}
		mime, _, preview, err := env.Posts.OpenReadableImage(ctx, reader.ID, id, 1, "preview")
		if err != nil || mime != "image/svg+xml" {
			t.Fatalf("team preview MIME = %q, %v", mime, err)
		}
		_ = preview.Close()

		empty := " \n\t "
		if _, err := env.Posts.Update(ctx, posts.UpdateInput{Actor: a, ID: id, ExpectedVersion: 1, AltText: &empty}); err == nil {
			t.Fatal("blank alt text saved")
		}
		long := strings.Repeat("é", 301)
		if _, err := env.Posts.Update(ctx, posts.UpdateInput{Actor: a, ID: id, ExpectedVersion: 1, AltText: &long}); err == nil {
			t.Fatal("oversize alt text saved")
		}
		title, newAlt := "RenamedImageTitle", strings.Repeat("é", 300)
		p, err := env.Posts.Update(ctx, posts.UpdateInput{Actor: a, ID: id, ExpectedVersion: 1, AltText: &newAlt})
		if err != nil || p.Version != 2 || p.AltText != newAlt || p.File.SHA256 != preflight.SHA256 {
			t.Fatalf("alt edit = %+v, %v", p, err)
		}
		if _, _, _, err := env.Posts.OpenReadableImage(ctx, reader.ID, id, 1, "preview"); !errors.Is(err, posts.ErrConflict) {
			t.Fatalf("stale current preview: %v", err)
		}
		first, err := env.Posts.Revision(ctx, a, id, 1)
		if err != nil || first.AltText != alt {
			t.Fatalf("historical alt = %q, %v", first.AltText, err)
		}
		if _, _, _, err := env.Posts.OpenImageRevision(ctx, member, id, 1, "preview"); !errors.Is(err, posts.ErrNotFound) {
			t.Fatalf("teammate opened history: %v", err)
		}

		png := testkit.PNG(t, 3, 4)
		data := base64.StdEncoding.EncodeToString(png)
		replacementFile := posts.FileSource{Name: "replacementbasename.png", DataBase64: &data}
		replacement, err := env.Posts.UpdateArtifactFile(ctx, posts.UpdateInput{Actor: a, ID: id, ExpectedVersion: 2, Title: &title}, posts.FormatImage, &replacementFile, validate)
		if err != nil || replacement.Version != 3 || replacement.Metadata.File.MIME != "image/png" ||
			replacement.Validation.SHA256 != fmt.Sprintf("%x", sha256.Sum256(png)) {
			t.Fatalf("replacement = %+v, %v", replacement, err)
		}
		search(member, "originalbasename", 0)
		search(member, "replacementbasename", 1)
		search(member, "RenamedImageTitle", 1)
		mime, _, preview, err = env.Posts.OpenImageRevision(ctx, a, id, 1, "preview")
		if err != nil || mime != "image/svg+xml" {
			t.Fatalf("old preview after replacement = %q, %v", mime, err)
		}
		_ = preview.Close()
		d, originalReader, err := env.Posts.OpenFileRevision(ctx, a, id, 1)
		if err != nil {
			t.Fatal(err)
		}
		exact, err := io.ReadAll(originalReader)
		_ = originalReader.Close()
		if err != nil || string(exact) != svg || d.SHA256 != preflight.SHA256 {
			t.Fatalf("historical original size = %d, descriptor = %+v, error = %v", len(exact), d, err)
		}

		mediaOwner := env.MediaOwner(author.ID)
		uploaded, _, err := env.Media.Upload(ctx, mediaOwner, media.UploadInput{Data: png, Alt: "Embedded image"})
		if err != nil {
			t.Fatal(err)
		}
		env.Clock.Advance(time.Now().Add(25 * time.Hour).Sub(env.Clock.Now()))
		if removed, err := env.Posts.SweepFileOrphans(ctx); err != nil || removed != 0 {
			t.Fatalf("swept referenced originals or previews: %d, %v", removed, err)
		}
		if err := env.Posts.Delete(ctx, a, id); err != nil {
			t.Fatal(err)
		}
		search(member, "replacementbasename", 0)
		if removed, err := env.Posts.SweepFileOrphans(ctx); err != nil || removed != 8 {
			t.Fatalf("swept %d blobs after deletion, want both originals and all six previews: %v", removed, err)
		}
		_, embedded, err := env.Media.OpenPublic(ctx, uploaded.ID)
		if err != nil {
			t.Fatal(err)
		}
		exact, err = io.ReadAll(embedded)
		_ = embedded.Close()
		if err != nil || !bytes.Equal(exact, png) {
			t.Fatalf("embedded image differs after standalone delete, error = %v", err)
		}
	})
}
