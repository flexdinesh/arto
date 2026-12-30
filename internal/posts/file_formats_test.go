package posts_test

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestFileFormatsOnFreshSchema(t *testing.T) {
	t.Parallel()
	testkit.EachEngine(t, func(t *testing.T, env *testkit.Env) {
		u := env.Owner(t, "author", "Author")
		env.Persona(t, u.ID, "writer", "Writer")
		a := env.Actor(u.ID)
		for _, tc := range []struct {
			format   posts.Format
			mime     string
			filename string
			body     string
		}{
			{posts.FormatTXT, "text/plain", "empty.txt", ""},
			{posts.FormatLog, "text/plain", "run.log", "info started"},
			{posts.FormatCSV, "text/csv", "report.csv", "name,count"},
			{posts.FormatJSON, "application/json", "record.json", `{"result":9223372036854775808}`},
		} {
			f := posts.ValidatedFile{
				FileDescriptor: posts.FileDescriptor{
					Format: tc.format, Name: tc.filename, MIME: tc.mime, SizeBytes: int64(len(tc.body)),
					SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(tc.body))), ValidationVersion: 1,
				},
				Source: strings.NewReader(tc.body),
			}
			p := filePost(t, env.Posts, a, posts.VisibilityPrivate, posts.StatusDraft, f)
			d := readFile(t, env.Posts, a, p.ID, 1, true, tc.body)
			if !reflect.DeepEqual(d, f.FileDescriptor) {
				t.Fatalf("format %s descriptor mismatch: %+v", tc.format, d)
			}
			oversized := f
			oversized.SizeBytes = posts.MaxTextFileBytes + 1
			if _, err := env.Posts.UpdateFile(t.Context(), posts.UpdateInput{Actor: a, ID: p.ID, ExpectedVersion: 1}, &oversized); err == nil {
				t.Fatalf("format %s accepted an oversize descriptor", tc.format)
			}
		}
	})
}
