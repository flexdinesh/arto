package web

import (
	"bufio"
	"errors"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/posts"
)

const (
	filePageBytes = 8 << 10
	fileRowBytes  = 4 << 10
	filePageRows  = 96
	fileReadBlock = 4 << 10
)

var errFileCursor = errors.New("invalid file page position")

type fileCursor struct {
	Line    int    `json:"line,omitempty"`
	Offset  int64  `json:"offset"`
	Back    *int64 `json:"back,omitempty"`
	End     *int64 `json:"end,omitempty"`
	Tail    bool   `json:"tail,omitempty"`
	From    int    `json:"from,omitempty"`
	Through int    `json:"through,omitempty"`
}

func parseFileCursor(q url.Values, prefix string) (fileCursor, error) {
	p := fileCursor{Line: 1, Offset: -1}
	if raw := q.Get(prefix + "offset"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return p, errFileCursor
		}
		p.Offset = n
	}
	if raw := q.Get(prefix + "line"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return p, errFileCursor
		}
		p.Line = n
	}
	for _, field := range []struct {
		key string
		dst **int64
	}{{"back", &p.Back}, {"end", &p.End}} {
		if raw := q.Get(prefix + field.key); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 0 || p.Offset < 0 {
				return p, errFileCursor
			}
			*field.dst = &n
		}
	}
	p.Tail = q.Get(prefix+"tail") == "1"
	return p, nil
}

func (p fileCursor) addQuery(q url.Values, prefix string) {
	if p.Tail {
		q.Set(prefix+"tail", "1")
		return
	}
	if p.Offset < 0 {
		q.Set(prefix+"line", strconv.Itoa(p.Line))
		return
	}
	q.Set(prefix+"offset", strconv.FormatInt(p.Offset, 10))
	if p.Back != nil {
		q.Set(prefix+"back", strconv.FormatInt(*p.Back, 10))
	}
	if p.End != nil {
		q.Set(prefix+"end", strconv.FormatInt(*p.End, 10))
	}
}

type fileRow struct {
	Line       int    `json:"line"`
	Offset     int64  `json:"offset"`
	Text       string `json:"text"`
	Continued  bool   `json:"continued"`
	Partial    bool   `json:"partial,omitempty"`
	Level      byte   `json:"level"`
	LevelLabel string `json:"-"`
}

type filePage struct {
	Rows             []fileRow   `json:"rows"`
	Next             *fileCursor `json:"next,omitempty"`
	Previous         *fileCursor `json:"previous,omitempty"`
	Continues        bool        `json:"continues,omitempty"`
	StartsInsideLine bool        `json:"starts_inside_line,omitempty"`
}

// A scanner moves only across complete UTF-8 runes and logical line
// terminators. The persisted checkpoints obey the same boundary rules.
type fileScanner struct {
	*bufio.Reader
	fileCursor
	size      int64
	continued bool
}

func (s *fileScanner) next() (rune, int, error) {
	n := min(int64(utf8.UTFMax), s.size-s.Offset)
	if n == 0 {
		return 0, 0, io.EOF
	}
	buf, err := s.Peek(int(n))
	if errors.Is(err, io.EOF) {
		return 0, 0, io.ErrUnexpectedEOF
	}
	if err != nil {
		return 0, 0, err
	}
	r, size := utf8.DecodeRune(buf)
	if r == utf8.RuneError && size == 1 {
		return 0, 0, posts.ErrFileStorage
	}
	if r == '\r' && len(buf) > 1 && buf[1] == '\n' {
		size++
	}
	return r, size, nil
}

func (s *fileScanner) step(r rune, n int) {
	_, _ = s.Discard(n)
	s.Offset += int64(n)
	s.continued = r != '\r' && r != '\n'
	if !s.continued {
		s.Line++
	}
}

func filePageStart(reader io.ReadSeeker, d posts.FileDescriptor, target fileCursor) (*fileScanner, error) {
	if target.Offset >= d.SizeBytes && target.Offset != 0 || (target.Offset < 0 && target.Line > max(1, d.Lines)) {
		return nil, errFileCursor
	}
	index := sort.Search(len(d.Checkpoints), func(i int) bool {
		c := d.Checkpoints[i]
		if target.Offset >= 0 {
			return c.Offset > target.Offset
		}
		return c.Line > target.Line || (c.Line == target.Line && c.Continued)
	})
	s := &fileScanner{fileCursor: fileCursor{Line: 1}, size: d.SizeBytes}
	if index > 0 {
		c := d.Checkpoints[index-1]
		s.fileCursor, s.continued = fileCursor{Line: c.Line, Offset: c.Offset}, c.Continued
	}
	if _, err := reader.Seek(s.Offset, io.SeekStart); err != nil {
		return nil, err
	}
	s.Reader = bufio.NewReaderSize(reader, fileReadBlock)
	if s.Offset == 0 && d.SizeBytes >= 3 && d.Format != posts.FormatJSON && d.Format != posts.FormatCSV {
		if b, err := s.Peek(3); err == nil && string(b) == "\uFEFF" {
			_, _ = s.Discard(3)
			s.Offset = 3
		}
	}
	for s.Offset < target.Offset || (target.Offset < 0 && s.Line < target.Line) {
		r, n, err := s.next()
		if err != nil {
			return nil, err
		}
		if target.Offset >= 0 && s.Offset+int64(n) > target.Offset {
			break
		}
		s.step(r, n)
	}
	return s, nil
}

func readFilePage(reader io.ReadSeeker, d posts.FileDescriptor, target fileCursor) (filePage, error) {
	if target.Tail && d.Lines > 0 {
		last, err := tailFilePage(reader, d.SizeBytes)
		if err != nil {
			return filePage{}, err
		}
		target = *last
	}
	page, err := readFilePageSized(reader, d, target, fileRowBytes, filePageRows)
	if err == nil {
		err = labelLogRows(reader, d, page.Rows)
	}
	return page, err
}

func readFilePageSized(reader io.ReadSeeker, d posts.FileDescriptor, target fileCursor, rowBytes, rowCount int) (filePage, error) {
	page := filePage{Rows: []fileRow{}}
	s, err := filePageStart(reader, d, target)
	if err != nil {
		return page, err
	}
	if target.Through > d.Lines || target.From > s.Line || (target.Through > 0 && s.Line > target.Through) {
		return filePage{}, errFileCursor
	}
	start := s.fileCursor
	continued := s.continued
	page.StartsInsideLine = continued
	end := d.SizeBytes
	if target.End != nil {
		end = *target.End
		if end <= s.Offset || end > d.SizeBytes {
			return filePage{}, errFileCursor
		}
	}
	for s.Offset < end && s.Offset-start.Offset < filePageBytes && len(page.Rows) < rowCount && (target.Through == 0 || s.Line <= target.Through) {
		row := fileRow{Line: s.Line, Offset: s.Offset, Continued: s.continued}
		var line strings.Builder
		for s.Offset < end {
			r, n, err := s.next()
			if err != nil {
				return filePage{}, err
			}
			terminator := r == '\r' || r == '\n'
			next := s.Offset + int64(n)
			if next > end || (!terminator && (next-start.Offset > filePageBytes || next-row.Offset > int64(rowBytes))) {
				break
			}
			s.step(r, n)
			if terminator {
				break
			}
			line.WriteRune(r)
		}
		if s.Offset == row.Offset {
			break
		}
		row.Text, row.Partial = line.String(), s.continued
		page.Rows = append(page.Rows, row)
		// Long lines have an explicit continuation on the next page.
		if s.continued {
			break
		}
	}
	if s.Offset == start.Offset && s.Offset < end {
		return filePage{}, errFileCursor
	}
	if s.Offset < d.SizeBytes && (target.Through == 0 || s.Line <= target.Through) {
		page.Next = &fileCursor{Line: s.Line, Offset: s.Offset, Back: &start.Offset, From: target.From, Through: target.Through}
		page.Continues = s.continued
	}
	if start.Line > 1 || continued {
		if target.Back != nil && *target.Back < start.Offset && start.Offset-*target.Back <= filePageBytes+2 {
			page.Previous = &fileCursor{Offset: *target.Back, End: &start.Offset}
		} else {
			page.Previous, err = previousFilePage(reader, start)
		}
	}
	if page.Previous != nil && target.From > 0 {
		lower, err := filePageStart(reader, d, fileCursor{Line: target.From, Offset: -1})
		if err != nil {
			return filePage{}, err
		}
		if lower.Offset >= start.Offset {
			page.Previous = nil
		} else {
			page.Previous.Offset = max(page.Previous.Offset, lower.Offset)
			page.Previous.From, page.Previous.Through = target.From, target.Through
		}
	}
	return page, err
}

// Backtrack at most one page of source. Start at a line boundary when one
// fits, or at a rune boundary inside a long line.
func previousFilePage(reader io.ReadSeeker, start fileCursor) (*fileCursor, error) {
	begin := max(0, start.Offset-fileRowBytes)
	if _, err := reader.Seek(begin, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, start.Offset-begin)
	if _, err := io.ReadFull(reader, buf); err != nil {
		return nil, err
	}
	line, first := start.Line, 0
	// Count line ends backward, excluding the one directly before the
	// requested page when it already begins at a new line.
	count := 0
	for i := len(buf) - 1; i >= 0; i-- {
		if buf[i] != '\r' && buf[i] != '\n' {
			continue
		}
		if count == filePageRows {
			first = i + 1
			break
		}
		line = max(1, line-1)
		count++
		if buf[i] == '\n' && i > 0 && buf[i-1] == '\r' {
			i--
		}
	}
	for first < len(buf) && !utf8.RuneStart(buf[first]) {
		first++
	}
	return &fileCursor{Line: line, Offset: begin + int64(first), End: &start.Offset}, nil
}

// Read a bounded suffix and land on a page that includes the final byte,
// even if the source ends inside a very long line.
func tailFilePage(reader io.ReadSeeker, size int64) (*fileCursor, error) {
	begin := max(0, size-fileRowBytes+utf8.UTFMax)
	if _, err := reader.Seek(begin, io.SeekStart); err != nil {
		return nil, err
	}
	b := make([]byte, size-begin)
	if _, err := io.ReadFull(reader, b); err != nil {
		return nil, err
	}
	lines := 0
	first := 0
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] != '\n' && b[i] != '\r' {
			continue
		}
		if i != len(b)-1 {
			lines++
			if lines == filePageRows {
				first = i + 1
				break
			}
		}
		if b[i] == '\n' && i > 0 && b[i-1] == '\r' {
			i--
		}
	}
	for first < len(b) && !utf8.RuneStart(b[first]) {
		first++
	}
	return &fileCursor{Offset: begin + int64(first)}, nil
}
