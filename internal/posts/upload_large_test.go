package posts_test

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func stagedLargeTXT(t testing.TB) (*posts.Service, posts.Actor, posts.FileSource, string) {
	t.Helper()
	env := testkit.NewSQLite(t, testkit.Options{})
	a := env.Actor(env.Owner(t, "writer", "Writer").ID)
	env.Persona(t, a.UserID, "writer", "Writer")
	b, err := blob.OpenFilesystem(t.TempDir())
	b = uploadOK(t, b, err)
	t.Cleanup(func() { _ = b.Close() })
	s := posts.NewService(env.DB, env.Search, posts.Options{Blobs: b})
	part := strings.Repeat("A", posts.FileChunkBytes-1) + "\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(part))
	hash := sha256.New()
	u := startUpload(t, s, a, posts.MaxTextFileBytes, "")
	for offset := int64(0); offset < posts.MaxTextFileBytes; offset += posts.FileChunkBytes {
		_, _ = hash.Write([]byte(part))
		progress, err := s.PutArtifactChunk(t.Context(), a, u.ID, offset, encoded)
		got := uploadOK(t, progress, err)
		if got.NextOffset != offset+posts.FileChunkBytes {
			t.Fatalf("at %d, got %d", offset, got.NextOffset)
		}
	}
	return s, a, posts.FileSource{Name: "synthetic.txt", UploadID: &u.ID}, fmt.Sprintf("%x", hash.Sum(nil))
}

func TestStagedUpload25MiB(t *testing.T) {
	t.Parallel()
	s, a, src, digest := stagedLargeTXT(t)
	ctx := t.Context()
	result, err := s.CreateArtifactFile(ctx, posts.CreateInput{Actor: a, Persona: "writer", Format: posts.FormatTXT}, src, posts.ValidateTXT)
	commit := uploadOK(t, result, err)
	if commit.Validation == nil || commit.Validation.SHA256 != digest || commit.Validation.ByteCount != posts.MaxTextFileBytes ||
		commit.Validation.Stats.Lines == nil || *commit.Validation.Stats.Lines != 100 {
		t.Fatalf("large receipt: %+v", commit.Validation)
	}
	last, err := s.ReadArtifactFile(ctx, a, commit.ID, commit.Version, posts.MaxTextFileBytes-2, 2)
	if err != nil || last.DataBase64 != "QQo=" || !last.EOF || last.SHA256 != digest {
		t.Fatalf("large tail: %+v, %v", last, err)
	}
}

func BenchmarkCheckStagedTXT25MiB(b *testing.B) {
	s, a, src, digest := stagedLargeTXT(b)
	b.ReportAllocs()
	b.SetBytes(posts.MaxTextFileBytes)
	for b.Loop() {
		receipt, err := s.CheckFile(b.Context(), a, posts.CheckInput{Format: posts.FormatTXT}, src, posts.ValidateTXT)
		if err != nil || !receipt.Valid || receipt.SHA256 != digest {
			b.Fatalf("large check: %+v, %v", receipt, err)
		}
	}
}
