package mcpserver

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/posts"
)

func (t *tools) registerFileTools(s *mcp.Server, readOnly *mcp.ToolAnnotations) {
	begin, err := jsonschema.For[agentops.BeginArtifactUploadInput](nil)
	if err != nil {
		panic(err)
	}
	begin.Properties["format"].Enum = []any{string(posts.FormatTXT), string(posts.FormatLog), string(posts.FormatJSON), string(posts.FormatCSV), string(posts.FormatImage)}
	mcp.AddTool(s, &mcp.Tool{
		Name: "begin_artifact_upload", Title: "Begin artifact upload", InputSchema: begin,
		Description: "Stages a file of known size (up to 25 MiB for TXT, Log, JSON and CSV or 5 MiB for Image). Optionally declare its SHA-256. Returns upload_id, expiry, chunk_size_bytes and next_offset. An empty TXT or Log upload starts complete.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, withFileCaller(t, t.ops.BeginArtifactUpload))
	mcp.AddTool(s, &mcp.Tool{
		Name: "put_artifact_chunk", Title: "Put artifact chunk",
		Description: "Sends standard padded base64 to an upload at its confirmed byte offset. Send 262144 decoded bytes per chunk except the last. An identical retry reports the current offset.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, withFileCaller(t, t.ops.PutArtifactChunk))
	mcp.AddTool(s, &mcp.Tool{
		Name: "abort_artifact_upload", Title: "Abort artifact upload",
		Description: "Aborts an unfinished or unused staged upload. Already committed files are unaffected.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, withFileCaller(t, func(ctx context.Context, c agentops.Caller, in agentops.AbortArtifactUploadInput) (abortResult, error) {
		err := t.ops.AbortArtifactUpload(ctx, c, in)
		return abortResult{Aborted: err == nil}, err
	}))
	mcp.AddTool(s, &mcp.Tool{
		Name: "read_artifact_file", Title: "Read artifact file",
		Description: "Reads exact source bytes from the artifact's current version. Supply id, version from get_artifact, zero-based byte offset and limit (1 to 262144). Returns base64, confirmed next offset, end of file, total bytes and the original SHA-256.",
		Annotations: readOnly,
	}, withFileCaller(t, t.ops.ReadArtifactFile))
}

type abortResult struct {
	Aborted bool `json:"aborted"`
}

func withFileCaller[In, Out any](t *tools, run func(context.Context, agentops.Caller, In) (Out, error)) mcp.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var zero Out
		c, err := t.caller(ctx, req.Extra)
		if err != nil {
			return nil, zero, err
		}
		out, err := run(ctx, c, in)
		return nil, out, err
	}
}

type fileProblem struct {
	Code       string  `json:"code"`
	Field      string  `json:"field,omitempty"`
	Fix        string  `json:"fix"`
	Offset     *int64  `json:"offset,omitempty"`
	Line       int     `json:"line,omitempty"`
	Column     int     `json:"column,omitempty"`
	Record     int     `json:"record,omitempty"`
	CSVField   int     `json:"csv_field,omitempty"`
	Pointer    *string `json:"pointer,omitempty"`
	NextOffset *int64  `json:"next_offset,omitempty"`
}

func (p fileProblem) result() *mcp.CallToolResult {
	message := p.Code + ": "
	if p.Field != "" {
		message += p.Field + ": "
	}
	if p.Record > 0 {
		message += fmt.Sprintf("line %d, record %d, field %d: ", p.Line, p.Record, p.CSVField)
	} else if p.Line > 0 && p.Column > 0 {
		message += fmt.Sprintf("line %d, column %d: ", p.Line, p.Column)
	}
	if p.Offset != nil {
		message += fmt.Sprintf("byte %d: ", *p.Offset)
	}
	if p.Pointer != nil && *p.Pointer != "" {
		message += fmt.Sprintf("pointer %q: ", *p.Pointer)
	}
	res := textResult(message + p.Fix)
	res.IsError = true
	res.StructuredContent = p
	return res
}

func fileOperationProblem(err error) fileProblem {
	var finding *posts.FileRejection
	var invalid *posts.ValidationError
	var offset *posts.UploadOffsetError
	switch {
	case errors.As(err, &finding):
		f := finding.Finding
		return fileProblem{Code: f.Code, Field: f.Field, Fix: f.Fix, Offset: f.Offset, Line: f.Line, Column: f.Column, Record: f.Record, CSVField: f.CSVField, Pointer: f.Pointer}
	case errors.As(err, &offset):
		return fileProblem{Code: "upload_offset", Fix: offset.Error(), NextOffset: &offset.NextOffset}
	case errors.As(err, &invalid):
		return fileProblem{Code: "invalid_input", Field: invalid.Field, Fix: invalid.Message}
	case errors.Is(err, posts.ErrNotFound):
		return fileProblem{Code: "not_found", Fix: "check the artifact or upload ID and the active team"}
	case errors.Is(err, posts.ErrConflict):
		return fileProblem{Code: "version_conflict", Fix: "call get_artifact for the current version and retry if appropriate"}
	case errors.Is(err, posts.ErrUploadAborted):
		return fileProblem{Code: "upload_aborted", Fix: posts.ErrUploadAborted.Error()}
	case errors.Is(err, posts.ErrUploadExpired):
		return fileProblem{Code: "upload_expired", Fix: posts.ErrUploadExpired.Error()}
	case errors.Is(err, posts.ErrUploadConsumed):
		return fileProblem{Code: "upload_consumed", Fix: posts.ErrUploadConsumed.Error()}
	case errors.Is(err, posts.ErrUploadQuota):
		return fileProblem{Code: "upload_quota", Fix: posts.ErrUploadQuota.Error()}
	case errors.Is(err, posts.ErrFileMissing):
		return fileProblem{Code: "file_unavailable", Fix: "the original file is unavailable"}
	case errors.Is(err, posts.ErrFileStorage):
		return fileProblem{Code: "file_storage", Fix: "retry later or report it to the site operator"}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fileProblem{Code: "cancelled", Fix: "retry when ready"}
	case strings.HasPrefix(err.Error(), "validating \"arguments\""):
		// SDK schema errors can include the rejected input itself.
		return fileProblem{Code: "invalid_arguments", Fix: "use the input schema and correct the field names and types"}
	default:
		return fileProblem{Code: "file_operation_failed", Fix: "check access and input, then retry"}
	}
}

// fileToolGuards rejects malformed Unicode before the SDK can replace it.
// It also prevents schema and provider errors from reflecting client data.
func fileToolGuards(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if !ok || call.Params == nil {
			return next(ctx, method, req)
		}
		raw := call.Params.Arguments
		switch call.Params.Name {
		case "check_artifact", "create_artifact", "update_artifact":
			if len(raw) > 0 && !jsontext.Value(raw).IsValid() {
				return invalidFileJSON(), nil
			}
			var fields map[string]json.RawMessage
			if len(raw) > 0 && json.Unmarshal(raw, &fields) != nil {
				return fileProblem{Code: "invalid_arguments", Fix: "supply an object matching the tool's input schema"}.result(), nil
			}
			file := fields["file"]
			var format string
			_ = json.Unmarshal(fields["format"], &format)
			if (len(file) == 0 || string(file) == "null") && !posts.Format(format).IsReadableFile() {
				return next(ctx, method, req)
			}
			if len(fields["body_markdown"]) > 0 || len(fields["artifact_html"]) > 0 {
				return fileProblem{Code: "file_source", Field: "file", Fix: "omit body_markdown and artifact_html for file formats"}.result(), nil
			}
		case "begin_artifact_upload", "put_artifact_chunk", "abort_artifact_upload", "read_artifact_file":
			if len(raw) > 0 && !jsontext.Value(raw).IsValid() {
				return invalidFileJSON(), nil
			}
		default:
			return next(ctx, method, req)
		}
		res, err := next(ctx, method, req)
		if result, ok := res.(*mcp.CallToolResult); ok && result != nil && result.GetError() != nil {
			return fileOperationProblem(result.GetError()).result(), nil
		}
		return res, err
	}
}

func invalidFileJSON() *mcp.CallToolResult {
	return fileProblem{Code: "invalid_json", Fix: "send valid UTF-8 JSON with unique field names and complete Unicode escapes"}.result()
}

func writeFileReceipt(b *strings.Builder, v posts.FileValidation) {
	fmt.Fprintf(b, "\nFile checked: %d bytes. SHA-256 %s.", v.ByteCount, v.SHA256)
	for _, warning := range v.Warnings {
		fmt.Fprintf(b, "\n- [%s] %s", warning.Code, warning.Fix)
	}
	writeOmittedFindings(b, v.FindingCount-len(v.Warnings))
}
