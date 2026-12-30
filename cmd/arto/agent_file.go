package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/posts"
)

type artifactCLI struct {
	path, name, output *string
	source             *agentops.FileSource
	hasHeader          *string
	format             posts.Format
}

func argValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func (f *artifactCLI) flags(flags *flag.FlagSet) {
	optionalFlag(flags, &f.path, "file", fmt.Sprintf("local path or - for stdin (TXT, Log, JSON, CSV up to %d MiB, Image up to %d MiB)",
		posts.MaxTextFileBytes>>20, posts.MaxImageFileBytes>>20))
	optionalFlag(flags, &f.name, "file-name", "override the download basename, including its extension")
	optionalFlag(flags, &f.hasHeader, "has-header", "CSV only, true (default) or false")
}

func (f *artifactCLI) basename() string {
	if f.name == nil && f.path != nil && *f.path != "-" {
		return filepath.Base(*f.path)
	}
	return argValue(f.name)
}

func (f *artifactCLI) input(format posts.Format, legacyName string, body, html *string) (*agentops.FileSource, error) {
	if f.hasHeader != nil && format != posts.FormatCSV {
		return nil, errors.New("--has-header requires --format csv and --file")
	}
	if f.path == nil && f.name == nil && !format.IsReadableFile() {
		return nil, nil
	}
	if err := required("--file", argValue(f.path)); err != nil {
		return nil, err
	}
	if !format.IsReadableFile() || legacyName != "" || body != nil || html != nil {
		return nil, errors.New("--file requires TXT, Log, JSON, CSV or Image. Use --file-name to override the basename and omit --filename, --body-file and --html-file")
	}
	name := f.basename()
	if err := posts.ValidateFilename(name); err != nil {
		return nil, fmt.Errorf("--file-name: %w", err)
	}
	if format != posts.FormatImage && name != "" && !strings.EqualFold(filepath.Ext(name), "."+string(format)) {
		return nil, fmt.Errorf("the file basename must end in .%s. Use --file-name to override it", format)
	}
	f.format = format
	f.source = &agentops.FileSource{Name: name}
	if f.hasHeader != nil {
		switch *f.hasHeader {
		case "true", "false":
			hasHeader := *f.hasHeader == "true"
			f.source.HasHeader = &hasHeader
		default:
			return nil, errors.New("--has-header must be true or false")
		}
	}
	return f.source, nil
}

func (f *artifactCLI) checkOutput() error {
	if f.output == nil {
		return nil
	}
	path := *f.output
	if path == "" || path == "-" || strings.HasSuffix(path, string(os.PathSeparator)) {
		return errors.New("--output requires a new local file path")
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("--output already exists; choose a new path")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("--output: %w", err)
	}
	return nil
}

type artifactCaller interface {
	Call(context.Context, string, any) (any, error)
}

func (f *artifactCLI) call(ctx context.Context, client artifactCaller, tool string, input any) (_ any, err error) {
	if f.source == nil {
		out, err := client.Call(ctx, tool, input)
		if err == nil && f.output != nil {
			err = downloadArtifact(ctx, client, *f.output, out)
		}
		return out, err
	}
	limit := artifactSizeLimit(f.format)
	data, err := openArtifactInput(ctx, *f.path, os.Stdin, limit)
	if errors.Is(err, errArtifactTooLarge) {
		return nil, fmt.Errorf("--file exceeds the %d-byte %s limit", limit, strings.ToUpper(string(f.format)))
	}
	if err != nil {
		return nil, err
	}
	defer data.close()
	if data.reader == nil {
		encoded := base64.StdEncoding.EncodeToString(data.inline)
		f.source.DataBase64 = &encoded
	} else {
		uploadID, err := stageArtifact(ctx, client, f.format, data)
		if err != nil {
			return nil, err
		}
		f.source.UploadID = &uploadID
		defer func() {
			if err != nil || tool == "check_artifact" {
				err = errors.Join(err, abortArtifact(ctx, client, &uploadID))
			}
		}()
	}
	out, err := client.Call(ctx, tool, input)
	if err != nil {
		return nil, err
	}
	var receipt struct {
		File *posts.FileValidation `json:"file_validation"`
	}
	if err := decodeArtifactResult(out, &receipt); err != nil {
		return nil, err
	}
	if receipt.File == nil || !receipt.File.Valid || receipt.File.Format != f.format ||
		receipt.File.ByteCount != data.size || receipt.File.SHA256 != data.digest {
		return nil, errors.New("file receipt did not verify the submitted bytes; inspect the artifact before retrying")
	}
	return out, nil
}

type artifactInput struct {
	reader io.Reader
	inline []byte
	size   int64
	digest string
	check  func() error
	close  func()
}

func inlineArtifact(data []byte) artifactInput {
	digest := sha256.Sum256(data)
	return artifactInput{inline: data, size: int64(len(data)), digest: hex.EncodeToString(digest[:]), close: func() {}}
}

func artifactSizeLimit(format posts.Format) int64 {
	if format == posts.FormatImage {
		return posts.MaxImageFileBytes
	}
	return posts.MaxTextFileBytes
}

func openArtifactInput(ctx context.Context, path string, stdin io.Reader, limit int64) (artifactInput, error) {
	if path == "-" {
		return openArtifactStdin(ctx, stdin, limit)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return artifactInput{}, fmt.Errorf("open --file: %w", err)
	}
	in, err := readArtifactPath(ctx, f, path, limit)
	if err != nil || in.reader == nil {
		_ = f.Close()
	}
	return in, err
}

var errArtifactChanged = errors.New("--file changed while reading; retry with a stable file")
var errArtifactTooLarge = errors.New("file exceeds size limit")

func readArtifactPath(ctx context.Context, f *os.File, path string, limit int64) (artifactInput, error) {
	start, err := f.Stat()
	if err != nil {
		return artifactInput{}, fmt.Errorf("stat --file: %w", err)
	}
	if !start.Mode().IsRegular() {
		return artifactInput{}, errors.New("--file requires a regular file or - for stdin")
	}
	if start.Size() > limit {
		return artifactInput{}, errArtifactTooLarge
	}
	check := func() error {
		current, err := os.Stat(path)
		if err != nil || !os.SameFile(start, current) ||
			current.Size() != start.Size() || !current.ModTime().Equal(start.ModTime()) {
			return errArtifactChanged
		}
		return ctx.Err()
	}
	r := &artifactReader{ctx: ctx, source: f}
	if start.Size() <= posts.FileChunkBytes {
		data, err := io.ReadAll(io.LimitReader(r, start.Size()+1))
		if err != nil {
			return artifactInput{}, err
		}
		if int64(len(data)) != start.Size() {
			return artifactInput{}, errArtifactChanged
		}
		return inlineArtifact(data), check()
	}
	in, err := hashArtifactInput(r, limit)
	if err != nil {
		return artifactInput{}, err
	}
	if in.size != start.Size() {
		return artifactInput{}, errArtifactChanged
	}
	if err := check(); err != nil {
		return artifactInput{}, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return artifactInput{}, err
	}
	in.reader, in.check, in.close = r, check, func() { _ = f.Close() }
	return in, nil
}

// The server needs an exact byte count before staging. Buffer one part of
// stdin, then spool only larger streams to a private, unlinked client file.
func openArtifactStdin(ctx context.Context, stdin io.Reader, limit int64) (artifactInput, error) {
	r := &artifactReader{ctx: ctx, source: stdin, interruptible: true}
	first := make([]byte, posts.FileChunkBytes+1)
	n, err := io.ReadFull(r, first)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return inlineArtifact(first[:n]), ctx.Err()
	}
	if err != nil {
		return artifactInput{}, err
	}
	f, err := os.CreateTemp("", "arto-input-*")
	if err != nil {
		return artifactInput{}, err
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return artifactInput{}, err
	}
	hasher := sha256.New()
	writer := io.MultiWriter(f, hasher)
	if _, err := writer.Write(first); err != nil {
		_ = f.Close()
		return artifactInput{}, err
	}
	rest, err := io.Copy(writer, io.LimitReader(r, limit-int64(n)+1))
	size := int64(n) + rest
	if err != nil || size > limit {
		_ = f.Close()
		if err != nil {
			return artifactInput{}, err
		}
		return artifactInput{}, errArtifactTooLarge
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return artifactInput{}, err
	}
	return artifactInput{reader: &artifactReader{ctx: ctx, source: f}, size: size,
		digest: hex.EncodeToString(hasher.Sum(nil)), check: ctx.Err, close: func() { _ = f.Close() }}, nil
}

func hashArtifactInput(r io.Reader, limit int64) (artifactInput, error) {
	digest := sha256.New()
	size, err := io.Copy(digest, io.LimitReader(r, limit+1))
	if err != nil {
		return artifactInput{}, err
	}
	if size > limit {
		return artifactInput{}, errArtifactTooLarge
	}
	return artifactInput{size: size, digest: hex.EncodeToString(digest.Sum(nil))}, nil
}

type artifactReader struct {
	ctx           context.Context
	source        io.Reader
	interruptible bool
	scratch       []byte
}

func (r *artifactReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if !r.interruptible {
		return r.source.Read(p)
	}
	// A blocked stdin read must not retain the CLI on Ctrl-C. Its private
	// buffer belongs to that read even if cancellation wins the select.
	type result struct {
		n   int
		err error
	}
	if cap(r.scratch) < len(p) {
		r.scratch = make([]byte, len(p))
	}
	buffer := r.scratch[:len(p)]
	done := make(chan result, 1)
	go func() {
		n, err := r.source.Read(buffer)
		done <- result{n, err}
	}()
	select {
	case got := <-done:
		copy(p, buffer[:got.n])
		return got.n, got.err
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	}
}

func decodeArtifactResult(value any, dst any) error {
	wire, err := json.Marshal(value)
	if err != nil || json.Unmarshal(wire, dst) != nil {
		return errors.New("invalid file response from Arto")
	}
	return nil
}

func artifactCall[T any](ctx context.Context, c artifactCaller, tool string, input any) (T, error) {
	var out T
	result, err := c.Call(ctx, tool, input)
	if err != nil {
		return out, err
	}
	err = decodeArtifactResult(result, &out)
	return out, err
}

func stageArtifact(ctx context.Context, client artifactCaller, format posts.Format, in artifactInput) (_ string, err error) {
	progress, err := artifactCall[posts.UploadProgress](ctx, client, "begin_artifact_upload",
		agentops.BeginArtifactUploadInput{Format: string(format), SizeBytes: &in.size, SHA256: in.digest})
	if err != nil {
		return "", err
	}
	id := progress.ID
	if id == "" {
		return "", errors.New("missing file upload ID")
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, abortArtifact(ctx, client, &id))
		}
	}()
	if progress.ChunkBytes != posts.FileChunkBytes || progress.NextOffset != 0 {
		return "", errors.New("invalid starting upload position or chunk size")
	}
	buffer := make([]byte, progress.ChunkBytes)
	digest := sha256.New()
	for offset := int64(0); offset < in.size; {
		n := int(min(int64(len(buffer)), in.size-offset))
		part := buffer[:n]
		if _, err := io.ReadFull(in.reader, part); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return "", errArtifactChanged
			}
			return "", err
		}
		_, _ = digest.Write(part)
		progress, err := artifactCall[posts.UploadProgress](ctx, client, "put_artifact_chunk", agentops.PutArtifactChunkInput{
			UploadID: id, Offset: offset, DataBase64: base64.StdEncoding.EncodeToString(part),
		})
		if err != nil {
			return "", err
		}
		offset += int64(n)
		if progress.ID != id || progress.ChunkBytes != len(buffer) || progress.NextOffset != offset {
			return "", errors.New("upload response did not confirm the sent file bytes")
		}
	}
	_, err = io.ReadFull(in.reader, buffer[:1])
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if err == nil || hex.EncodeToString(digest.Sum(nil)) != in.digest {
		return "", errArtifactChanged
	}
	if err := in.check(); err != nil {
		return "", err
	}
	return id, nil
}

func abortArtifact(ctx context.Context, client artifactCaller, id *string) error {
	if id == nil {
		return nil
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := client.Call(cleanup, "abort_artifact_upload", agentops.AbortArtifactUploadInput{UploadID: *id}); err != nil {
		return fmt.Errorf("could not confirm upload cleanup; unused uploads expire automatically: %w", err)
	}
	return nil
}

type downloadableArtifact struct {
	ID      string       `json:"id"`
	Format  posts.Format `json:"format"`
	Version int          `json:"version"`
	File    *struct {
		ByteCount int64  `json:"byte_count"`
		SHA256    string `json:"sha256"`
	} `json:"file"`
}

func downloadArtifact(ctx context.Context, client artifactCaller, path string, result any) error {
	var meta downloadableArtifact
	if err := decodeArtifactResult(result, &meta); err != nil {
		return err
	}
	if !meta.Format.IsReadableFile() || meta.File == nil {
		return errors.New("--output requires a TXT, Log, JSON, CSV or Image artifact with a verified original")
	}
	digest, err := hex.DecodeString(meta.File.SHA256)
	if err != nil || len(digest) != sha256.Size || meta.ID == "" || meta.Version < 1 ||
		meta.File.ByteCount < 0 || meta.File.ByteCount > artifactSizeLimit(meta.Format) {
		return errors.New("invalid file version, size or digest in artifact metadata")
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".arto-output-*")
	if err != nil {
		return fmt.Errorf("prepare --output: %w", err)
	}
	defer func() {
		_ = temp.Close()
		_ = os.Remove(temp.Name())
	}()
	if err := reconstructArtifact(ctx, client, meta, temp); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Link the completed file atomically. Existing files and symlinks fail
	// with EEXIST, including paths created during the transfer.
	if err := os.Link(temp.Name(), path); err != nil {
		return fmt.Errorf("install --output without overwriting: %w", err)
	}
	return nil
}

func reconstructArtifact(ctx context.Context, client artifactCaller, meta downloadableArtifact, out io.Writer) error {
	digest := sha256.New()
	writer := io.MultiWriter(out, digest)
	total := meta.File.ByteCount
	for offset := int64(0); ; {
		part, err := artifactCall[posts.FileRange](ctx, client, "read_artifact_file", agentops.ReadArtifactFileInput{
			ID: meta.ID, Version: meta.Version, Offset: offset, Limit: posts.FileChunkBytes,
		})
		if err != nil {
			return err
		}
		next := offset + min(int64(posts.FileChunkBytes), total-offset)
		if part.Version != meta.Version || part.SHA256 != meta.File.SHA256 || part.TotalBytes != total ||
			part.Offset != offset || part.NextOffset != next || part.EOF != (next == total) ||
			len(part.DataBase64) != base64.StdEncoding.EncodedLen(int(next-offset)) {
			return errors.New("file response changed version, bounds or digest; retry from artifact get")
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(part.DataBase64)
		if err != nil || int64(len(decoded)) != next-offset {
			return errors.New("invalid bytes in file response")
		}
		if _, err := writer.Write(decoded); err != nil {
			return err
		}
		if part.EOF {
			break
		}
		offset = next
	}
	if hex.EncodeToString(digest.Sum(nil)) != meta.File.SHA256 {
		return errors.New("download failed SHA-256 verification; no output was written")
	}
	return ctx.Err()
}
