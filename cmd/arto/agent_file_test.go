package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/posts"
)

type callArtifactTool func(context.Context, string, any) (any, error)

func (f callArtifactTool) Call(ctx context.Context, tool string, input any) (any, error) {
	return f(ctx, tool, input)
}

func TestCLIStagedFileAbortsOnChangeOrCancellation(t *testing.T) {
	const chunk = posts.FileChunkBytes
	data := strings.Repeat("x", chunk+1)
	for _, scenario := range []string{"changed", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			file, err := openArtifactInput(ctx, "-", strings.NewReader(data), posts.MaxTextFileBytes)
			if err != nil {
				t.Fatal(err)
			}
			defer file.close()
			if scenario == "changed" {
				// Preserve length and corrupt only the bytes after hashing.
				file.reader = strings.NewReader(data[:chunk] + "y")
			}
			var offset int64
			aborted := false
			client := callArtifactTool(func(callCtx context.Context, tool string, arg any) (any, error) {
				switch tool {
				case "begin_artifact_upload":
					in := arg.(agentops.BeginArtifactUploadInput)
					if *in.SizeBytes != int64(len(data)) || in.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) {
						t.Fatal("begin did not pin the input size and digest")
					}
				case "put_artifact_chunk":
					in := arg.(agentops.PutArtifactChunkInput)
					part, err := base64.StdEncoding.DecodeString(in.DataBase64)
					if err != nil || in.UploadID != "upload" || in.Offset != offset || len(part) > chunk {
						t.Fatalf("bad chunk at %d: %v", offset, err)
					}
					offset += int64(len(part))
					if scenario == "cancelled" {
						cancel()
						return nil, callCtx.Err()
					}
				case "abort_artifact_upload":
					if arg.(agentops.AbortArtifactUploadInput).UploadID != "upload" || callCtx.Err() != nil {
						t.Fatal("abort did not run with a live context and the staged ID")
					}
					aborted = true
				default:
					t.Fatalf("unexpected tool %s", tool)
				}
				return posts.UploadProgress{ID: "upload", ChunkBytes: chunk, NextOffset: offset}, nil
			})
			want := errArtifactChanged
			if scenario == "cancelled" {
				want = context.Canceled
			}
			id, err := stageArtifact(ctx, client, posts.FormatTXT, file)
			if id != "" || !errors.Is(err, want) || !aborted {
				t.Fatalf("stage returned %q, %v, aborted %v", id, err, aborted)
			}
		})
	}
}

func TestCLIFileDownloadPublishesOnlyExactBytesAtUnusedPath(t *testing.T) {
	const original = "\ufeffline\r\nlast"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(original)))
	meta := map[string]any{"format": "txt", "id": "file", "version": 2,
		"file": map[string]any{"byte_count": len(original), "sha256": hash}}
	for _, scenario := range []string{"digest mismatch", "competing writer", "success"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "file.txt")
			client := callArtifactTool(func(_ context.Context, tool string, arg any) (any, error) {
				req := arg.(agentops.ReadArtifactFileInput)
				if tool != "read_artifact_file" || req.ID != "file" || req.Version != 2 || req.Offset != 0 {
					t.Fatalf("read used unexpected version or offset: %+v", req)
				}
				data := original
				switch scenario {
				case "digest mismatch":
					data = original[:len(original)-1] + "x"
				case "competing writer":
					if err := os.WriteFile(target, []byte("existing bytes"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return posts.FileRange{DataBase64: base64.StdEncoding.EncodeToString([]byte(data)), Version: 2,
					NextOffset: int64(len(data)), TotalBytes: int64(len(data)), SHA256: hash, EOF: true}, nil
			})
			err := downloadArtifact(t.Context(), client, target, meta)
			got, readErr := os.ReadFile(target)
			switch scenario {
			case "digest mismatch":
				if err == nil || !errors.Is(readErr, os.ErrNotExist) {
					t.Fatalf("corrupt output committed: %v, %v", err, readErr)
				}
			case "competing writer":
				if !errors.Is(err, os.ErrExist) || readErr != nil || string(got) != "existing bytes" {
					t.Fatalf("existing output was modified: %v, %v", err, readErr)
				}
			case "success":
				if err != nil || readErr != nil || string(got) != original {
					t.Fatalf("exact output was not installed: %v, %v", err, readErr)
				}
			}
			partials, err := filepath.Glob(filepath.Join(dir, ".arto-output-*"))
			if err != nil || len(partials) != 0 {
				t.Fatalf("leftover partial output: %v, %v", partials, err)
			}
		})
	}
}

func TestCLIFileStdinCancelsBlockedRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pipe, writer := io.Pipe()
	defer writer.Close()
	defer pipe.Close()
	started := make(chan struct{})
	stdin := artifactTestReader(func(p []byte) (int, error) {
		close(started)
		return pipe.Read(p)
	})
	go func() {
		<-started
		cancel()
	}()
	if _, err := openArtifactInput(ctx, "-", stdin, posts.MaxTextFileBytes); !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked stdin did not cancel: %v", err)
	}
}

type artifactTestReader func([]byte) (int, error)

func (f artifactTestReader) Read(p []byte) (int, error) { return f(p) }
