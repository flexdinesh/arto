package posts

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/blob"
)

// FileSource is shared by preflight, creation and replacement. A pointer
// distinguishes an explicitly empty input from an omitted source.
type FileSource struct {
	Name       string  `json:"name,omitempty" jsonschema:"Optional safe basename with a verified extension, without a path. Images use .png, .jpg, .jpeg, .webp, .gif or .svg. Used for downloads and to infer a title when omitted. When not supplied, the download name comes from the saved slug."`
	Text       *string `json:"text,omitempty" jsonschema:"Inline UTF-8 text, up to 262144 bytes. TXT and Log accept an empty string."`
	DataBase64 *string `json:"data_base64,omitempty" jsonschema:"Inline exact bytes in standard padded base64, up to 262144 decoded bytes."`
	HasHeader  *bool   `json:"has_header,omitempty" jsonschema:"CSV only. Treat the first record as column headings in the saved starting view. Defaults to true. Requires a CSV source."`
	UploadID   *string `json:"upload_id,omitempty" jsonschema:"Opaque ID from a complete upload staged by this caller."`
}

type FileFinding struct {
	Code     string  `json:"code"`
	Field    string  `json:"field"`
	Offset   *int64  `json:"offset,omitempty"`
	Line     int     `json:"line,omitempty"`
	Record   int     `json:"record,omitempty"`
	CSVField int     `json:"csv_field,omitempty"`
	Column   int     `json:"column,omitempty"`
	Pointer  *string `json:"pointer,omitempty"`
	Fix      string  `json:"fix"`
}

type FileStats struct {
	HasHeader     *bool          `json:"has_header,omitempty"`
	Records       *int           `json:"records,omitempty"`
	Rows          *int           `json:"rows,omitempty"`
	MaxColumns    *int           `json:"max_columns,omitempty"`
	RaggedRecords *int           `json:"ragged_records,omitempty"`
	FormulaCells  *int           `json:"formula_cells,omitempty"`
	JSONRoot      string         `json:"root_type,omitempty"`
	JSONCount     *int           `json:"top_level_count,omitempty"`
	JSONDepth     *int           `json:"max_depth,omitempty"`
	LevelCounts   map[string]int `json:"level_counts,omitempty"`
	Lines         *int           `json:"lines,omitempty"`
	Width         *int           `json:"width,omitempty"`
	Height        *int           `json:"height,omitempty"`
	MIME          string         `json:"mime,omitempty"`
	Animated      *bool          `json:"animated,omitempty"`
	Frames        *int           `json:"frames,omitempty"`
}

type FileValidation struct {
	Valid        bool          `json:"valid"`
	Format       Format        `json:"format"`
	ByteCount    int64         `json:"byte_count"`
	SHA256       string        `json:"sha256"`
	Stats        FileStats     `json:"stats"`
	Warnings     []FileFinding `json:"warnings"`
	FindingCount int           `json:"finding_count"`
	Truncated    bool          `json:"truncated"`
	Title        string        `json:"-"`
	TitleOrigin  TitleOrigin   `json:"-"`
}

// FileRejection is a safe diagnostic from source validation. Fixes and codes
// are authored by validators and must never contain source or provider text.
type FileRejection struct {
	Finding FileFinding `json:"finding"`
}

func (e *FileRejection) Error() string { return e.Finding.Code + ": " + e.Finding.Fix }

// FileFacts supplies verified semantics. Shared transfer code owns length,
// SHA-256, filename checks, and the lifetime of the reader.
type FileFacts struct {
	CSV               *CSVIndex
	JSON              *JSONIndex
	image             *validatedImage
	sourceLines       int
	logCounts         LogLevelCounts
	logBlocks         map[int][]byte
	MIME              string
	ValidationVersion int
	Stats             FileStats
	Checkpoints       []FileCheckpoint
	Warnings          []FileFinding
	FindingCount      int
}

// FileValidator reads incrementally. It must propagate stream errors and
// return safe diagnostics for invalid input. Each format owns its validator.
type FileValidator func(context.Context, io.Reader) (FileFacts, error)

func rejectFile(code, field, fix string, offset *int64) error {
	return &FileRejection{Finding: FileFinding{Code: code, Field: field, Fix: fix, Offset: offset}}
}

// ValidateTXT checks UTF-8 and counts logical lines without normalizing bytes.
// A leading BOM is an encoding marker and CR, LF and CRLF are terminators.
func ValidateTXT(ctx context.Context, source io.Reader) (FileFacts, error) {
	return validateTextSnapshot(ctx, source, nil)
}

func validateTextSnapshot(ctx context.Context, source io.Reader, log *logScan) (FileFacts, error) {
	reader := bufio.NewReaderSize(source, 32*1024)
	var offset int64
	var lines int
	var afterCR, unterminated bool
	var checkpoints []FileCheckpoint
	nextCheckpoint := int64(fileCheckpointStride)
	for {
		if err := ctx.Err(); err != nil {
			return FileFacts{}, err
		}
		r, n, err := reader.ReadRune()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return FileFacts{}, err
		}
		if offset+int64(n) > MaxTextFileBytes {
			limit := int64(MaxTextFileBytes)
			return FileFacts{}, rejectFile("file_limit", "file", "reduce the original to at most 26214400 bytes", &limit)
		}
		if r == utf8.RuneError && n == 1 {
			return FileFacts{}, rejectFile("invalid_utf8", "file", "encode the file as UTF-8", &offset)
		}
		if r == 0 {
			return FileFacts{}, rejectFile("nul_byte", "file", "remove NUL bytes from the text file", &offset)
		}
		if offset == 0 && r == '\uFEFF' {
			offset += int64(n)
			continue
		}
		if offset >= nextCheckpoint && !(afterCR && r == '\n') {
			checkpoints = append(checkpoints, FileCheckpoint{Line: lines + 1, Offset: offset, Continued: unterminated})
			nextCheckpoint = offset + fileCheckpointStride
		}
		offset += int64(n)
		switch r {
		case '\r':
			if log != nil {
				log.finish(lines)
			}
			lines++
			unterminated = false
		case '\n':
			if !afterCR {
				if log != nil {
					log.finish(lines)
				}
				lines++
			}
			unterminated = false
		default:
			if log != nil {
				log.add(r)
			}
			unterminated = true
		}
		afterCR = r == '\r'
	}
	if unterminated {
		if log != nil {
			log.finish(lines)
		}
		lines++
	}
	facts := FileFacts{MIME: "text/plain", ValidationVersion: 2, Stats: FileStats{Lines: &lines}, Checkpoints: checkpoints}
	if lines == 0 {
		facts.Warnings = []FileFinding{{Code: "empty_file", Field: "file", Fix: "add text if the file should contain readable content"}}
	}
	return facts, nil
}

func (f FileSource) check(format Format) error {
	if f.HasHeader != nil && format != FormatCSV {
		return rejectFile("csv_header_format", "file.has_header", "supply has_header only with a CSV source", nil)
	}
	if err := validateStoredFilename(f.Name); err != nil {
		return err
	}
	switch {
	case f.Text != nil && f.DataBase64 == nil && f.UploadID == nil,
		f.Text == nil && f.DataBase64 != nil && f.UploadID == nil,
		f.Text == nil && f.DataBase64 == nil && f.UploadID != nil:
		return nil
	default:
		return rejectFile("file_source", "file", "supply exactly one of text, data_base64 or upload_id", nil)
	}
}

func validateStoredFilename(name string) error {
	if err := ValidateFilename(name); err != nil || strings.ContainsFunc(name, func(r rune) bool {
		return unicode.Is(unicode.Bidi_Control, r)
	}) {
		return rejectFile("unsafe_name", "file.name", "supply a basename without a path or control characters, up to 255 UTF-8 bytes", nil)
	}
	return nil
}

func verifyFileName(d FileDescriptor) error {
	if d.Name == "" {
		return nil
	}
	ext := strings.ToLower(path.Ext(d.Name))
	if ext == "."+d.extension() || (d.MIME == "image/jpeg" && ext == ".jpeg") {
		return nil
	}
	return rejectFile("extension_mismatch", "file.name", "use a filename extension matching the verified file type, or omit the name", nil)
}

type fileInput struct {
	open   func() io.Reader
	size   int64
	digest string
}

func (s *Service) fileInput(ctx context.Context, a Actor, format Format, f FileSource) (fileInput, error) {
	if f.UploadID != nil {
		u, err := s.scopedUpload(ctx, s.db.Read, a, *f.UploadID)
		if err != nil {
			return fileInput{}, uploadError(ctx, err)
		}
		if err := u.available(); err != nil {
			return fileInput{}, err
		}
		if u.format != format {
			return fileInput{}, rejectFile("upload_format", "file.upload_id", "use an upload declared for this format", nil)
		}
		if u.NextOffset != u.size {
			return fileInput{}, &UploadOffsetError{NextOffset: u.NextOffset}
		}
		parts, err := s.snapshotParts(ctx, a, u)
		if err != nil {
			return fileInput{}, err
		}
		return fileInput{size: u.size, digest: u.digest, open: func() io.Reader {
			return &stagedReader{ctx: ctx, s: s, parts: parts}
		}}, nil
	}
	if err := requireMember(ctx, s.db.Read, s.teams, a); err != nil {
		return fileInput{}, uploadError(ctx, err)
	}
	if f.Text != nil {
		if len(*f.Text) > FileChunkBytes {
			return fileInput{}, rejectFile("inline_limit", "file.text", "use a staged upload for more than 262144 bytes", nil)
		}
		// Snapshot the string once so check and attachment use the same bytes.
		source := *f.Text
		if !utf8.ValidString(source) {
			return fileInput{}, rejectFile("invalid_utf8", "file.text", "encode text as UTF-8 or use data_base64 for exact bytes", nil)
		}
		return fileInput{size: int64(len(source)), open: func() io.Reader { return strings.NewReader(source) }}, nil
	}
	data, err := decodeFileBase64(*f.DataBase64, "file.data_base64")
	if err != nil {
		return fileInput{}, err
	}
	source := string(data)
	return fileInput{size: int64(len(source)), open: func() io.Reader { return strings.NewReader(source) }}, nil
}

func fileWarnings(format Format, size int64, digest string, facts FileFacts) FileValidation {
	count := max(facts.FindingCount, len(facts.Warnings))
	receipt := FileValidation{Valid: true, Format: format, ByteCount: size, SHA256: digest, Stats: facts.Stats,
		Warnings: []FileFinding{}, FindingCount: count}
	// Leave room for the receipt envelope, including the facts and digest.
	budget := 15 * 1024
	for _, w := range facts.Warnings {
		data, err := json.Marshal(w)
		if err != nil || len(data)+1 > budget || len(receipt.Warnings) == 20 {
			break
		}
		budget -= len(data) + 1
		receipt.Warnings = append(receipt.Warnings, w)
	}
	receipt.Truncated = count > len(receipt.Warnings)
	return receipt
}

func metricValue(n *int) int {
	if n != nil {
		return *n
	}
	return 0
}

func verifyFileDigest(got []byte, want string) (string, error) {
	digest := hex.EncodeToString(got)
	if want != "" && want != digest {
		return "", rejectFile("digest_mismatch", "file.upload_id", "begin a new upload with the correct SHA-256 and resend the original bytes", nil)
	}
	return digest, nil
}

// CheckFile validates metadata and the exact source without creating a post,
// permanent file, revision or job. Caller selects the format's validator.
func (s *Service) CheckFile(ctx context.Context, a Actor, in CheckInput, f FileSource, validate FileValidator) (FileValidation, error) {
	ctx = blob.PrivateContext(ctx)
	if in.BodyMarkdown != "" || in.ArtifactHTML != "" || in.Filename != "" {
		return FileValidation{}, invalid("file", "supply file without body_markdown, artifact_html or filename")
	}
	c := content{format: in.Format, title: singleLine(in.Title), summary: in.Summary, alt: in.AltText,
		cover: in.CoverImageURL, canonical: in.CanonicalURL, status: StatusDraft}
	if err := c.validateMetadata(); err != nil {
		return FileValidation{}, err
	}
	if err := f.check(in.Format); err != nil {
		return FileValidation{}, err
	}
	if err := c.selectTitle(f.Name); err != nil {
		return FileValidation{}, err
	}
	_, receipt, err := s.validateFile(ctx, a, in.Format, f, validate, false)
	if err == nil {
		receipt.Title, receipt.TitleOrigin = c.title, c.titleOrigin
	}
	return receipt, err
}

func (s *Service) validateFile(ctx context.Context, a Actor, format Format, f FileSource, validate FileValidator, save bool) (ValidatedFile, FileValidation, error) {
	fail := func(err error) (ValidatedFile, FileValidation, error) {
		return ValidatedFile{}, FileValidation{Format: format}, err
	}
	if err := requireActor(a); err != nil {
		return fail(err)
	}
	if !format.isStoredFile() || validate == nil {
		return fail(invalid("format", "supply a file format with a validator"))
	}
	if err := f.check(format); err != nil {
		return fail(err)
	}
	in, err := s.fileInput(ctx, a, format, f)
	if err != nil {
		return fail(err)
	}
	hash := sha256.New()
	bounded := &io.LimitedReader{R: in.open(), N: in.size + 1}
	reader := io.TeeReader(bounded, hash)
	if format == FormatCSV && f.HasHeader != nil && !*f.HasHeader {
		validate = func(ctx context.Context, reader io.Reader) (FileFacts, error) {
			return validateCSV(ctx, reader, false)
		}
	}
	if format == FormatImage {
		validate = func(ctx context.Context, reader io.Reader) (FileFacts, error) {
			return validateImage(ctx, reader, save)
		}
	}
	facts, err := validate(ctx, reader)
	if err != nil {
		return fail(err)
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		return fail(err)
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if bounded.N != 1 {
		return fail(rejectFile("length_mismatch", "file", "send the exact number of bytes declared for the upload", nil))
	}
	digest, err := verifyFileDigest(hash.Sum(nil), in.digest)
	if err != nil {
		return fail(err)
	}
	d := FileDescriptor{Format: format, Name: f.Name, MIME: facts.MIME, SHA256: digest,
		SizeBytes: in.size, ValidationVersion: facts.ValidationVersion, Lines: max(facts.sourceLines, metricValue(facts.Stats.Lines)), JSON: facts.JSON, CSV: facts.CSV,
		Rows: metricValue(facts.Stats.Rows), Width: metricValue(facts.Stats.Width), Height: metricValue(facts.Stats.Height),
		Checkpoints: facts.Checkpoints, LogCounts: facts.logCounts, logBlocks: facts.logBlocks}
	file := ValidatedFile{FileDescriptor: d, Source: in.open()}
	if facts.image != nil {
		file.Image, file.image = &facts.image.facts, facts.image
	}
	if err := file.checkDescriptor(); err != nil {
		return fail(err)
	}
	return file, fileWarnings(format, in.size, digest, facts), nil
}
