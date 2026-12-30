package posts

import (
	"bufio"
	"context"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxJSONDepth      = 256
	jsonFirstChildren = 24
)

// JSONSpan describes an original token or container. Keys and values remain
// in the original blob, including their quotes and escapes.
type JSONSpan struct {
	Start, End       int64
	KeyStart, KeyEnd int64
	Type             string
	Count            int
}

type JSONIndex struct {
	Root  JSONSpan
	Depth int
	First []JSONSpan
}

func (n JSONSpan) Container() bool { return n.Type == "array" || n.Type == "object" }

func (d FileDescriptor) validJSONIndex() bool {
	if d.JSON == nil {
		// Pre-activation fixtures and descriptors have no JSON preview.
		return d.Format != FormatJSON || d.ValidationVersion == 1
	}
	validSpan := func(n JSONSpan) bool {
		switch n.Type {
		case "object", "array", "string", "number", "boolean", "null":
		default:
			return false
		}
		return n.Start >= 0 && n.End > n.Start && n.End <= d.SizeBytes &&
			n.Count >= 0 && int64(n.Count) <= d.SizeBytes && (n.Container() || n.Count == 0)
	}
	idx := d.JSON
	if d.Format != FormatJSON || !validSpan(idx.Root) || idx.Depth < 0 || idx.Depth > maxJSONDepth ||
		(idx.Depth > 0) != idx.Root.Container() || len(idx.First) != min(idx.Root.Count, jsonFirstChildren) {
		return false
	}
	last := idx.Root.Start
	for _, n := range idx.First {
		if !validSpan(n) || n.Start <= last || n.End >= idx.Root.End {
			return false
		}
		if idx.Root.Type == "object" && !(n.KeyStart > last && n.KeyEnd > n.KeyStart && n.KeyEnd < n.Start) ||
			idx.Root.Type == "array" && (n.KeyStart != 0 || n.KeyEnd != 0) {
			return false
		}
		last = n.End
	}
	return true
}

// ValidateJSON recognizes RFC 8259 tokens without materializing values. It
// retains decoded names only while checking uniqueness in their own object.
func ValidateJSON(ctx context.Context, source io.Reader) (FileFacts, error) {
	p := jsonScan{ctx: ctx, input: bufio.NewReaderSize(source, 32<<10), line: 1, column: 1, nextCheckpoint: fileCheckpointStride}
	p.next()
	var warnings []FileFinding
	if p.r == '\uFEFF' && p.err == nil {
		warnings = []FileFinding{{Code: "json_bom", Field: "file", Offset: new(int64), Fix: "remove the UTF-8 byte order mark for maximum interoperability"}}
		p.next()
		p.unterminated = false
		p.column = 1
	}
	p.space()
	root := p.value(0)
	p.space()
	if p.err == nil && p.n != 0 {
		p.reject("json_trailing_data", "supply exactly one complete JSON value")
	}
	if p.err != nil {
		return FileFacts{}, p.err
	}
	lines := p.line - 1
	if p.unterminated {
		lines++
	}
	stats := FileStats{JSONRoot: root.Type, JSONDepth: &p.depth}
	if root.Container() {
		stats.JSONCount = &root.Count
	}
	return FileFacts{
		MIME: "application/json", ValidationVersion: 2, Stats: stats, Warnings: warnings,
		JSON: &JSONIndex{Root: root, Depth: p.depth, First: p.first}, sourceLines: lines, Checkpoints: p.checkpoints,
	}, nil
}

type jsonScan struct {
	ctx                    context.Context
	input                  *bufio.Reader
	r                      rune
	n                      int
	err                    error
	offset, nextCheckpoint int64
	line, column, depth    int
	afterCR, unterminated  bool
	checkpoints            []FileCheckpoint
	first                  []JSONSpan
	path                   [maxJSONDepth]int
	pathLen                int
}

func (p *jsonScan) reject(code, fix string) {
	if p.err != nil {
		return
	}
	offset := p.offset
	// Array indices are safe to echo. Object names may contain secrets.
	var path strings.Builder
	safe := true
	for _, i := range p.path[:p.pathLen] {
		if i < 0 {
			safe = false
			break
		}
		path.WriteByte('/')
		path.WriteString(strconv.Itoa(i))
	}
	var pointer *string
	if safe {
		s := path.String()
		pointer = &s
	}
	p.err = &FileRejection{Finding: FileFinding{
		Code: code, Field: "file", Fix: fix, Offset: &offset, Line: p.line, Column: p.column, Pointer: pointer,
	}}
}

func (p *jsonScan) next() {
	if p.err != nil {
		return
	}
	p.offset += int64(p.n)
	switch {
	case p.r == '\r':
		p.line++
		p.column = 1
		p.unterminated = false
	case p.r == '\n':
		if !p.afterCR {
			p.line++
		}
		p.column = 1
		p.unterminated = false
	case p.n > 0:
		p.column++
		p.unterminated = true
	}
	p.afterCR = p.r == '\r'
	if p.offset%4096 < utf8.UTFMax {
		if err := p.ctx.Err(); err != nil {
			p.err = err
			return
		}
	}
	r, n, err := p.input.ReadRune()
	p.r, p.n = r, n
	switch {
	case err == io.EOF:
		return
	case err != nil:
		p.err = err
	case p.offset+int64(n) > MaxTextFileBytes:
		p.reject("file_limit", "reduce the original to at most 26214400 bytes")
	case r == utf8.RuneError && n == 1:
		p.reject("invalid_utf8", "encode the file as UTF-8")
	case r == 0:
		p.reject("nul_byte", "remove NUL bytes from the file")
	case p.offset >= p.nextCheckpoint && !(p.afterCR && r == '\n'):
		p.checkpoints = append(p.checkpoints, FileCheckpoint{Line: p.line, Offset: p.offset, Continued: p.unterminated})
		p.nextCheckpoint = p.offset + fileCheckpointStride
	}
}

func (p *jsonScan) space() {
	for p.err == nil && (p.r == ' ' || p.r == '\t' || p.r == '\n' || p.r == '\r') {
		p.next()
	}
}

func (p *jsonScan) value(depth int) JSONSpan {
	n := JSONSpan{Start: p.offset}
	if p.err != nil {
		return n
	}
	switch p.r {
	case '{', '[':
		if depth == maxJSONDepth {
			p.reject("json_depth", "limit nesting to 256 containers")
			break
		}
		n.Type, n.Count = p.container(depth)
	case '"':
		n.Type = "string"
		p.string(false)
	case 't':
		n.Type = "boolean"
		p.literal("true")
	case 'f':
		n.Type = "boolean"
		p.literal("false")
	case 'n':
		n.Type = "null"
		p.literal("null")
	default:
		if p.r == '-' || digit(p.r) {
			n.Type = "number"
			p.number()
		} else {
			p.reject("json_value", "supply a JSON object, array, quoted string, finite number, true, false or null")
		}
	}
	n.End = p.offset
	return n
}

func (p *jsonScan) container(depth int) (string, int) {
	p.depth = max(p.depth, depth+1)
	kind, close := "array", ']'
	var names map[string]struct{}
	if p.r == '{' {
		kind, close = "object", '}'
		names = make(map[string]struct{})
	}
	p.next()
	p.space()
	count := 0
	if p.r == close && p.err == nil {
		p.next()
		return kind, count
	}
	for p.err == nil {
		p.pathLen = depth + 1
		p.path[depth] = count
		var keyStart, keyEnd int64
		if names != nil {
			p.path[depth] = -1
			if p.r != '"' {
				p.reject("json_member", "use a double-quoted object member name and omit trailing commas")
				break
			}
			keyStart = p.offset
			key := p.string(true)
			keyEnd = p.offset
			if p.err != nil {
				break
			}
			if _, exists := names[key]; exists {
				p.reject("json_duplicate_key", "give each member of this object a unique decoded name")
				break
			}
			names[key] = struct{}{}
			p.space()
			if p.r != ':' {
				p.reject("json_colon", "put a colon between the member name and value")
				break
			}
			p.next()
			p.space()
		}
		n := p.value(depth + 1)
		if p.err != nil {
			break
		}
		if depth == 0 && count < jsonFirstChildren {
			n.KeyStart, n.KeyEnd = keyStart, keyEnd
			p.first = append(p.first, n)
		}
		count++
		p.pathLen = depth
		p.space()
		if p.r == close {
			p.next()
			break
		}
		if p.r != ',' {
			p.reject("json_separator", "separate items with a comma and close the container")
			break
		}
		p.next()
		p.space()
	}
	p.pathLen = depth
	return kind, count
}

func (p *jsonScan) literal(s string) {
	for _, r := range s {
		if p.r != r {
			p.reject("json_literal", "use true, false or null exactly")
			return
		}
		p.next()
	}
}

func digit(r rune) bool { return r >= '0' && r <= '9' }

func (p *jsonScan) digits() {
	for p.err == nil && digit(p.r) {
		p.next()
	}
}

func (p *jsonScan) requireDigits() {
	if !digit(p.r) {
		p.reject("json_number", "use JSON decimal syntax with digits after a sign, decimal point or exponent")
		return
	}
	p.digits()
}

func (p *jsonScan) number() {
	if p.r == '-' {
		p.next()
	}
	if p.r == '0' {
		p.next()
		if digit(p.r) {
			p.reject("json_number", "remove leading zeros from the integer part")
			return
		}
	} else {
		p.requireDigits()
	}
	if p.r == '.' {
		p.next()
		p.requireDigits()
	}
	if p.r == 'e' || p.r == 'E' {
		p.next()
		if p.r == '-' || p.r == '+' {
			p.next()
		}
		p.requireDigits()
	}
}

func (p *jsonScan) string(decode bool) string {
	var name strings.Builder
	p.next()
	for p.err == nil {
		r := p.r
		switch {
		case r == '"':
			p.next()
			return name.String()
		case r < 0x20:
			p.reject("json_string", "close the string and escape all control characters inside it")
		case r == '\\':
			p.next()
			r = p.escape()
		default:
			p.next()
		}
		if decode && p.err == nil {
			name.WriteRune(r)
		}
	}
	return ""
}

func (p *jsonScan) escape() rune {
	r := p.r
	p.next()
	switch r {
	case '"', '\\', '/':
		return r
	case 'b':
		return '\b'
	case 'f':
		return '\f'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case 'u':
		r = p.hex4()
		if r >= 0xD800 && r <= 0xDBFF && p.r == '\\' {
			p.next()
			if p.r == 'u' {
				p.next()
				next := p.hex4()
				if next >= 0xDC00 && next <= 0xDFFF {
					return utf16.DecodeRune(r, next)
				}
			}
		}
		if utf16.IsSurrogate(r) {
			p.reject("json_surrogate", "pair a high surrogate escape with its low surrogate escape")
		}
		return r
	default:
		p.reject("json_escape", "use a JSON escape or a Unicode escape with four hex digits")
		return 0
	}
}

func (p *jsonScan) hex4() rune {
	var value rune
	for range 4 {
		var n rune
		switch r := p.r; {
		case digit(r):
			n = r - '0'
		case r >= 'a' && r <= 'f':
			n = r - 'a' + 10
		case r >= 'A' && r <= 'F':
			n = r - 'A' + 10
		default:
			p.reject("json_escape", "follow a Unicode escape with four hex digits")
			return 0
		}
		value = value*16 + n
		p.next()
	}
	return value
}
