package posts

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

type csvState uint8

const (
	csvFieldStart csvState = iota
	csvBare
	csvQuoted
	csvAfterQuote
)

// CSVCursor resumes parsing on a UTF-8 and CRLF boundary. Record, Field and
// Line are one-based. The zero cursor represents the beginning of the file.
type CSVCursor struct {
	Offset              int64
	Line, Record, Field int
	state               csvState
	continued           bool
}

var csvBeginning = CSVCursor{Line: 1, Record: 1, Field: 1}

func (c CSVCursor) String() string {
	if c == (CSVCursor{}) {
		c = csvBeginning
	}
	return strconv.FormatInt(c.Offset, 10) + "." + strconv.Itoa(c.Line) + "." +
		strconv.Itoa(c.Record) + "." + strconv.Itoa(c.Field) + "." +
		strconv.Itoa(int(c.flags()))
}

func (c CSVCursor) flags() uint32 {
	flags := uint32(c.state)
	if c.continued {
		flags |= 4
	}
	return flags
}

func (c CSVCursor) valid() bool {
	// Finishing an unterminated final record advances Record on the same line.
	maxRecord := c.Line
	if c.continued && c.Field == 1 && c.state == csvFieldStart {
		maxRecord++
	}
	return c.Offset >= 0 && c.Offset <= MaxTextFileBytes && c.Line >= 1 &&
		int64(c.Line) <= c.Offset+1 && c.Record >= 1 && c.Record <= maxRecord &&
		c.Field >= 1 && int64(c.Field) <= c.Offset+1 &&
		(c.Offset != 0 || c == csvBeginning)
}

// ParseCSVCursor decodes a continuation position. Callers accepting a cursor
// from a URL must verify it against the saved file before resuming.
func ParseCSVCursor(encoded string) (CSVCursor, error) {
	var parts [5]int
	for i := range parts {
		part, rest, more := strings.Cut(encoded, ".")
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || n > MaxTextFileBytes+1 || more != (i < len(parts)-1) {
			return CSVCursor{}, ErrInvalidCSVCursor
		}
		parts[i] = int(n)
		encoded = rest
	}
	flags := parts[4]
	c := CSVCursor{
		Offset: int64(parts[0]), Line: parts[1], Record: parts[2], Field: parts[3],
		state: csvState(flags & 3), continued: flags&4 != 0,
	}
	if flags > 7 || !c.valid() {
		return CSVCursor{}, ErrInvalidCSVCursor
	}
	return c, nil
}

var ErrInvalidCSVCursor = errors.New("posts: invalid CSV continuation position")

// CSVPart contains decoded text from one cell. FieldEnd and RecordEnd also
// identify empty cells and records, which have no decoded text.
type CSVPart struct {
	From, Next          CSVCursor
	Value               string
	FieldEnd, RecordEnd bool
}

// CSVScanner traverses one original without retaining complete cells or rows.
type CSVScanner struct {
	ctx   context.Context
	input *bufio.Reader
	pos   CSVCursor
	end   int64
}

func NewCSVScanner(ctx context.Context, source io.Reader, start CSVCursor, end int64) *CSVScanner {
	if start == (CSVCursor{}) {
		start = csvBeginning
	}
	if end >= 0 {
		source = &io.LimitedReader{R: source, N: max(0, end-start.Offset)}
	}
	return &CSVScanner{ctx: ctx, input: bufio.NewReaderSize(source, 32<<10), pos: start, end: end}
}

func (s *CSVScanner) Cursor() CSVCursor { return s.pos }

// Next advances through one cell or part of it. Both budgets can be exceeded
// by at most three bytes so a part ends on a UTF-8 and CRLF boundary. A zero
// value budget discards decoded text. The reader must provide lookahead past
// the budget up to the original size. A truncated reader returns an error.
func (s *CSVScanner) Next(maxSourceBytes, maxValueBytes int) (CSVPart, error) {
	if err := s.ctx.Err(); err != nil {
		return CSVPart{}, err
	}
	part := CSVPart{From: s.pos}
	var value strings.Builder
	for s.pos.Offset-part.From.Offset < int64(max(1, maxSourceBytes)) &&
		(maxValueBytes <= 0 || value.Len() < maxValueBytes) {
		token, err := s.next()
		if err == io.EOF && s.pos.Offset > part.From.Offset {
			break
		}
		if err != nil {
			return CSVPart{}, err
		}
		if token.value != 0 && maxValueBytes > 0 {
			value.WriteRune(token.value)
			if token.crlf {
				value.WriteByte('\n')
			}
		}
		if token.fieldEnd {
			part.FieldEnd, part.RecordEnd = true, token.recordEnd
			break
		}
	}
	part.Value, part.Next = value.String(), s.pos
	return part, nil
}

type csvToken struct {
	value               rune
	crlf                bool
	fieldEnd, recordEnd bool
}

func (s *CSVScanner) reject(code, fix string) error {
	p := s.pos
	return &FileRejection{Finding: FileFinding{
		Code: code, Field: "file", Offset: &p.Offset, Line: p.Line, Record: p.Record, CSVField: p.Field, Fix: fix,
	}}
}

func (s *CSVScanner) next() (csvToken, error) {
	if s.pos.Offset&4095 < utf8.UTFMax {
		if err := s.ctx.Err(); err != nil {
			return csvToken{}, err
		}
	}
	r, n, err := s.input.ReadRune()
	switch {
	case err == io.EOF:
		if s.end >= 0 && s.pos.Offset < s.end {
			return csvToken{}, io.ErrUnexpectedEOF
		}
		if s.pos.state == csvQuoted {
			return csvToken{}, s.reject("csv_unclosed_quote", "close the quoted field with a double quote")
		}
		if s.pos.state == csvFieldStart && s.pos.Field == 1 {
			return csvToken{}, io.EOF
		}
		s.endRecord()
		return csvToken{fieldEnd: true, recordEnd: true}, nil
	case err != nil:
		return csvToken{}, err
	case s.pos.Offset+int64(n) > MaxTextFileBytes:
		return csvToken{}, s.reject("file_limit", "reduce the original to at most 26214400 bytes")
	case r == utf8.RuneError && n == 1:
		return csvToken{}, s.reject("invalid_utf8", "encode the file as UTF-8")
	case r == 0:
		return csvToken{}, s.reject("nul_byte", "remove NUL bytes from the file")
	case s.pos.Offset == 0 && r == '\uFEFF':
		s.pos.Offset += int64(n)
		return csvToken{}, nil
	}

	crlf := false
	if r == '\r' {
		b, err := s.input.Peek(1)
		if err != nil && (err != io.EOF || (s.end >= 0 && s.pos.Offset+1 < s.end)) {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return csvToken{}, err
		}
		crlf = len(b) != 0 && b[0] == '\n'
		if crlf {
			if s.pos.Offset+2 > MaxTextFileBytes {
				return csvToken{}, s.reject("file_limit", "reduce the original to at most 26214400 bytes")
			}
			_, _ = s.input.Discard(1)
			n++
		} else if s.pos.state != csvQuoted {
			return csvToken{}, s.reject("csv_newline", "use LF or CRLF between records")
		}
	}
	newline := r == '\n' || r == '\r'
	token := csvToken{}
	switch {
	case s.pos.state == csvQuoted:
		if r == '"' {
			s.pos.state = csvAfterQuote
		} else {
			token.value, token.crlf = r, crlf
		}
	case r == ',':
		token.fieldEnd = true
		s.pos.Field++
		s.pos.state = csvFieldStart
	case newline:
		token.fieldEnd, token.recordEnd = true, true
		s.endRecord()
	case r == '"':
		switch s.pos.state {
		case csvFieldStart:
			s.pos.state = csvQuoted
		case csvAfterQuote:
			token.value = r
			s.pos.state = csvQuoted
		default:
			return csvToken{}, s.reject("csv_quote", "quote the entire field and escape embedded double quotes by doubling them")
		}
	case s.pos.state == csvAfterQuote:
		return csvToken{}, s.reject("csv_quote", "follow the closing quote with a comma, record ending or end of file")
	default:
		s.pos.state = csvBare
		token.value = r
	}
	s.pos.Offset += int64(n)
	s.pos.continued = !newline
	if newline {
		s.pos.Line++
	}
	return token, nil
}

func (s *CSVScanner) endRecord() {
	s.pos.Record++
	s.pos.Field = 1
	s.pos.state = csvFieldStart
}
