package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/app"
	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
)

const agentUsage = `Agent commands:
  arto guide [--json]
  arto persona list [--json]
  arto artifact check|create|get|list|update|archive|unarchive [flags]
  arto group list|get|create|edit|add|remove|move|access|remove-unavailable|delete [flags]
  arto image upload --file PATH --alt TEXT [--json]
  arto mcp

Use --help after a command to see its flags. Authoring commands return JSON.
Guide prints Markdown by default. Commands use the local library by default.
Pass --url https://HOST on an authoring command to use hosted Arto.
The mcp command serves the local library over stdin and stdout.
`

func runAgent(ctx context.Context, args []string) int {
	name := args[0]
	rest := args[1:]
	switch name {
	case "persona", "artifact", "group", "image":
		if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help" {
			fmt.Fprint(os.Stderr, agentUsage)
			return 0
		}
		name += " " + rest[0]
		rest = rest[1:]
	}
	flags := flag.NewFlagSet("arto "+name, flag.ContinueOnError)
	if name == "mcp" {
		flags.Usage = func() { fmt.Fprintln(os.Stderr, "usage: arto mcp (serve MCP over stdio)") }
		if code, done := parseCommand(flags, rest); done {
			return code
		}
		return agentExit(withLocalAgent(ctx, "mcp", func(client *mcpserver.AgentClient) error {
			return client.RunStdio(ctx, slog.Default())
		}))
	}

	jsonOutput := flags.Bool("json", name != "guide", "print the JSON result")
	var hostedURL *string
	optionalFlag(flags, &hostedURL, "url", "hosted Arto origin, e.g. https://arto.example.com")
	var files artifactCLI
	tool, prepare := agentFlags(name, flags, &files)
	if prepare == nil {
		fmt.Fprintf(os.Stderr, "arto: unknown command %q; see arto --help\n", name)
		return 2
	}
	if code, done := parseCommand(flags, rest); done {
		return code
	}
	var origin string
	if hostedURL != nil {
		var err error
		origin, err = hostedOrigin(*hostedURL)
		if err != nil {
			fmt.Fprintln(os.Stderr, "arto:", err)
			return 2
		}
	}
	input, err := prepare()
	if err != nil {
		fmt.Fprintln(os.Stderr, "arto:", err)
		return 2
	}

	call := func(client *mcpserver.AgentClient) error {
		out, err := files.call(ctx, client, tool, input)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if name == "guide" {
			guide, ok := out.(string)
			if !ok {
				return errors.New("unexpected guide result")
			}
			if !*jsonOutput {
				_, err := fmt.Fprint(os.Stdout, guide)
				return err
			}
			out = map[string]string{"markdown": guide}
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	}
	if origin != "" {
		return agentExit(withHostedAgent(ctx, origin, call))
	}
	return agentExit(withLocalAgent(ctx, "cli", call))
}

func agentExit(err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, "arto:", err)
	return 1
}

func withLocalAgent(ctx context.Context, source string, run func(*mcpserver.AgentClient) error) error {
	build := localBuild()
	paths, err := localservice.Resolve(build.Identity)
	if err != nil {
		return err
	}
	if err := checkLocalConfig(paths); err != nil {
		return err
	}
	exe, err := localservice.Executable(os.Args[0])
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, localservice.DefaultWait)
	defer cancel()
	if _, err := localservice.NewController(paths, build, exe).Ensure(startup); err != nil {
		return err
	}
	httpClient := localservice.HTTPClient(paths)
	defer httpClient.CloseIdleConnections()
	endpoint := app.LocalAgentOrigin + app.LocalAgentPath + "/" + source
	client, err := mcpserver.ConnectLocal(startup, httpClient, endpoint, build.Version)
	if err != nil {
		return err
	}
	defer client.Close()
	return run(client)
}

func agentFlags(name string, flags *flag.FlagSet, files *artifactCLI) (string, func() (any, error)) {
	switch name {
	case "guide":
		return "get_artifact_guide", func() (any, error) { return struct{}{}, nil }
	case "persona list":
		return "list_personas", func() (any, error) { return struct{}{}, nil }
	case "artifact check":
		return "check_artifact", checkFlags(flags, files)
	case "artifact create":
		return "create_artifact", createFlags(flags, files)
	case "artifact get":
		id := flags.String("id", "", "artifact ID (required)")
		optionalFlag(flags, &files.output, "output", "write the exact TXT, Log, JSON, CSV or Image source to a new local file")
		return "get_artifact", func() (any, error) {
			if err := files.checkOutput(); err != nil {
				return nil, err
			}
			return agentops.GetPostInput{ID: *id}, required("--id", *id)
		}
	case "artifact list":
		var in agentops.ListPostsInput
		flags.StringVar(&in.Query, "query", "", "full-text search")
		flags.StringVar(&in.Format, "format", "", "page, markdown, mermaid, slides, html, design, txt, log, json, csv or image (default all)")
		flags.StringVar(&in.Status, "status", "", "draft, published or all (default all)")
		flags.StringVar(&in.Visibility, "visibility", "", "link, private or all (default all; local: private or all); hosted Arto with teams also accepts team")
		flags.StringVar(&in.Scope, "scope", "", "mine or team (default team: everything you can read)")
		flags.StringVar(&in.Persona, "persona", "", "filter by persona handle")
		flags.StringVar(&in.Archived, "archived", "", "exclude, include or only (default exclude)")
		flags.IntVar(&in.Limit, "limit", 0, "page size (default 20, max 100)")
		flags.IntVar(&in.Offset, "offset", 0, "number of matches to skip")
		return "list_artifacts", func() (any, error) { return in, nil }
	case "artifact update":
		return "update_artifact", updateFlags(flags, files)
	case "artifact archive", "artifact unarchive":
		id := flags.String("id", "", "artifact ID (required)")
		return "archive_artifact", func() (any, error) {
			return agentops.ArchivePostInput{ID: *id, Archived: name == "artifact archive"}, required("--id", *id)
		}
	case "group list":
		var in agentops.ListGroupsInput
		flags.StringVar(&in.Kind, "kind", "", "collection or series (default both)")
		flags.StringVar(&in.Scope, "scope", "", "mine or team")
		flags.IntVar(&in.Offset, "offset", 0, "number of groups to skip")
		flags.IntVar(&in.Limit, "limit", 0, "page size")
		return "list_groups", func() (any, error) { return in, nil }
	case "group get":
		id := flags.String("id", "", "group ID")
		return "get_group", func() (any, error) { return agentops.GetGroupInput{ID: *id}, required("--id", *id) }
	case "group create", "group edit", "group add", "group remove", "group move", "group access", "group remove-unavailable", "group delete":
		in := agentops.ChangeGroupInput{Action: strings.ReplaceAll(strings.TrimPrefix(name, "group "), "-", "_")}
		if in.Action == "create" {
			flags.StringVar(&in.Kind, "kind", "", "collection or series")
		} else {
			flags.StringVar(&in.ID, "id", "", "group ID")
			flags.IntVar(&in.ExpectedVersion, "expected-version", 0, "current group version from group get")
		}
		switch in.Action {
		case "create", "edit":
			flags.StringVar(&in.Title, "title", "", "group title")
			flags.StringVar(&in.Description, "description", "", "group description (replaced on edit)")
		case "add", "remove", "move":
			flags.StringVar(&in.ArtifactID, "artifact-id", "", "artifact ID")
			if in.Action == "move" {
				flags.IntVar(&in.Position, "position", 0, "new part number, starting at 1")
			}
		case "access":
			flags.BoolVar(&in.ApplyToAll, "apply-to-all", false, "also change every contained artifact everywhere it appears")
		}
		if in.Action == "create" || in.Action == "access" {
			flags.StringVar(&in.Visibility, "visibility", "", "private (local), team (teams enabled) or link (hosted)")
		}
		return "change_group", func() (any, error) { return in, nil }
	case "image upload":
		file := flags.String("file", "", "image file path, or - for stdin (required)")
		alt := flags.String("alt", "", "describe what the image shows (required)")
		return "upload_image", func() (any, error) {
			if err := required("--file", *file); err != nil {
				return nil, err
			}
			data, err := readAgentFile("--file", *file, media.DefaultMaxBytes)
			in := agentops.UploadImageInput{DataBase64: base64.StdEncoding.EncodeToString(data), Alt: *alt}
			if *file != "-" {
				in.Filename = filepath.Base(*file)
			}
			return in, err
		}
	}
	return "", nil
}

func checkFlags(flags *flag.FlagSet, files *artifactCLI) func() (any, error) {
	var in agentops.CheckPostInput
	flags.StringVar(&in.Summary, "summary", "", "optional summary, up to 300 characters")
	flags.StringVar(&in.AltText, "alt-text", "", "standalone image description (required for image, up to 300 characters)")
	flags.StringVar(&in.CoverImageURL, "cover-image-url", "", "cover /media/ path or HTTP(S) URL")
	flags.StringVar(&in.CanonicalURL, "canonical-url", "", "canonical HTTP(S) URL")
	flags.StringVar(&in.Format, "format", "", "page (default), markdown, mermaid, slides, html, design, txt, log, json, csv or image")
	flags.StringVar(&in.Title, "title", "", "title, up to 200 characters (default: leading H1, HTML title or file basename)")
	flags.StringVar(&in.Filename, "filename", "", "safe basename to use as a title hint, including extension")
	var body, html *string
	optionalFlag(flags, &body, "body-file", "Markdown or Mermaid file path, or - for stdin (required except for TXT, Log, JSON, CSV and Image)")
	optionalFlag(flags, &html, "html-file", "full HTML document path, or - for stdin")
	files.flags(flags)
	return func() (any, error) {
		source, err := files.input(posts.Format(in.Format), in.Filename, body, html)
		if err != nil {
			return nil, err
		}
		if source != nil {
			in.File = source
			return in, nil
		}
		if err := required("--body-file", argValue(body)); err != nil {
			return nil, err
		}
		if err := readPostFiles(body, html, &in.BodyMarkdown, &in.ArtifactHTML); err != nil {
			return nil, err
		}
		if in.Filename == "" {
			in.Filename = artifactBasename(in.Format, argValue(body), argValue(html))
		}
		if err := posts.ValidateFilename(in.Filename); err != nil {
			return nil, err
		}
		return in, nil
	}
}

func createFlags(flags *flag.FlagSet, files *artifactCLI) func() (any, error) {
	var in agentops.CreatePostInput
	flags.StringVar(&in.Persona, "persona", "", "persona handle (required)")
	flags.StringVar(&in.Title, "title", "", "title, up to 200 characters (default: leading H1, HTML title or file basename)")
	flags.StringVar(&in.Filename, "filename", "", "safe basename to use as a title hint, including extension")
	flags.StringVar(&in.Summary, "summary", "", "short library summary")
	flags.StringVar(&in.AltText, "alt-text", "", "standalone image description (required for image, up to 300 characters)")
	flags.StringVar(&in.CoverImageURL, "cover-image-url", "", "cover /media/ path or HTTP(S) URL")
	flags.StringVar(&in.CanonicalURL, "canonical-url", "", "canonical HTTP(S) URL")
	flags.StringVar(&in.Slug, "slug", "", "custom slug")
	flags.StringVar(&in.Status, "status", "", "draft or published (default published)")
	flags.StringVar(&in.Visibility, "visibility", "", "private, or link on hosted Arto; team (hosted, teams on)")
	flags.StringVar(&in.Format, "format", "", "page (default), markdown, mermaid, slides, html, design, txt, log, json, csv or image")
	var body, html *string
	optionalFlag(flags, &body, "body-file", "Markdown or Mermaid file path, or - for stdin (required except for TXT, Log, JSON, CSV and Image)")
	optionalFlag(flags, &html, "html-file", "full HTML document path, or - for stdin")
	files.flags(flags)
	return func() (any, error) {
		if err := required("--persona", in.Persona); err != nil {
			return nil, err
		}
		source, err := files.input(posts.Format(in.Format), in.Filename, body, html)
		if err != nil {
			return nil, err
		}
		if source != nil {
			in.File = source
			return in, nil
		}
		if err := required("--body-file", argValue(body)); err != nil {
			return nil, err
		}
		if err := readPostFiles(body, html, &in.BodyMarkdown, &in.ArtifactHTML); err != nil {
			return nil, err
		}
		if in.Filename == "" {
			in.Filename = artifactBasename(in.Format, argValue(body), argValue(html))
		}
		if err := posts.ValidateFilename(in.Filename); err != nil {
			return nil, err
		}
		return in, nil
	}
}

func artifactBasename(format, body, html string) string {
	file := body
	if format == "html" || format == "design" {
		file = html
	}
	if file == "" || file == "-" {
		return ""
	}
	name := filepath.Base(file)
	if posts.ValidateFilename(name) != nil {
		return ""
	}
	return name
}

func updateFlags(flags *flag.FlagSet, files *artifactCLI) func() (any, error) {
	var in agentops.UpdatePostInput
	var body, html *string
	flags.StringVar(&in.ID, "id", "", "artifact ID (required)")
	flags.IntVar(&in.ExpectedVersion, "expected-version", 0, "version from artifact get (required for all file edits)")
	flags.StringVar(&in.EditNote, "edit-note", "", "reason for the revision")
	optionalFlag(flags, &in.Persona, "persona", "new persona handle")
	optionalFlag(flags, &in.Title, "title", "new nonempty title (omit to keep the stored title)")
	optionalFlag(flags, &in.Summary, "summary", "new summary (empty clears)")
	optionalFlag(flags, &in.AltText, "alt-text", "new standalone image description, up to 300 characters")
	optionalFlag(flags, &in.CoverImageURL, "cover-image-url", "new cover /media/ path or HTTP(S) URL (empty clears)")
	optionalFlag(flags, &in.CanonicalURL, "canonical-url", "new canonical HTTP(S) URL (empty clears)")
	optionalFlag(flags, &in.Slug, "slug", "new slug (empty regenerates)")
	optionalFlag(flags, &in.Status, "status", "draft or published")
	optionalFlag(flags, &in.Visibility, "visibility", "private, or link on hosted Arto; team (hosted, teams on)")
	optionalFlag(flags, &in.Format, "format", "page, markdown, mermaid, slides, html, design, txt, log, json, csv or image (with --file, inferred from basename, or txt for unnamed stdin)")
	optionalFlag(flags, &body, "body-file", "replacement Markdown or Mermaid file path, or - for stdin")
	optionalFlag(flags, &html, "html-file", "replacement HTML path, or - for stdin (empty clears)")
	files.flags(flags)
	return func() (any, error) {
		if err := required("--id", in.ID); err != nil {
			return nil, err
		}
		if files.path != nil || files.name != nil || files.hasHeader != nil {
			format := posts.Format(argValue(in.Format))
			if in.Format == nil {
				ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(files.basename()), "."))
				switch ext {
				case "png", "jpg", "jpeg", "gif", "webp", "svg":
					format = posts.FormatImage
				default:
					format = posts.Format(ext)
				}
				if !format.IsReadableFile() {
					format = posts.FormatTXT
				}
				// Pin even the stdin default so the format is checked before writing.
				value := string(format)
				in.Format = &value
			}
			source, err := files.input(format, "", body, html)
			if err != nil {
				return nil, err
			}
			if in.ExpectedVersion < 1 {
				return nil, errors.New("--expected-version is required when replacing a file")
			}
			in.File = source
			return in, nil
		}
		var markdownText, htmlText string
		if err := readPostFiles(body, html, &markdownText, &htmlText); err != nil {
			return nil, err
		}
		if body != nil {
			in.BodyMarkdown = &markdownText
		}
		if html != nil {
			in.ArtifactHTML = &htmlText
		}
		return in, nil
	}
}

func optionalFlag(flags *flag.FlagSet, field **string, name, usage string) {
	flags.Func(name, "`value`: "+usage, func(value string) error {
		*field = &value
		return nil
	})
}

func required(flag, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required; see --help", flag)
	}
	return nil
}

func readPostFiles(body, html *string, markdownText, htmlText *string) error {
	if body != nil && html != nil && *body == "-" && *html == "-" {
		return errors.New("--body-file and --html-file cannot both read stdin")
	}
	for _, input := range []struct {
		flag string
		path *string
		out  *string
		max  int64
	}{
		{"--body-file", body, markdownText, posts.MaxBodyRunes * utf8.UTFMax},
		{"--html-file", html, htmlText, posts.MaxArtifactHTMLBytes},
	} {
		if input.path == nil || *input.path == "" {
			continue
		}
		data, err := readAgentFile(input.flag, *input.path, input.max)
		if err != nil {
			return err
		}
		if !utf8.Valid(data) {
			return fmt.Errorf("%s %q must contain UTF-8 text", input.flag, *input.path)
		}
		*input.out = string(data)
	}
	return nil
}

func readAgentFile(flag, path string, maxBytes int64) ([]byte, error) {
	var r io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", flag, err)
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s %q: %w", flag, path, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s %q exceeds the %d-byte limit", flag, path, maxBytes)
	}
	return data, nil
}
