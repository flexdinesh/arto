package posts

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"io"
	"regexp"
	"strings"
)

func (f Format) IsTextSnapshot() bool { return f == FormatTXT || f == FormatLog }

// Level IDs are persisted as nibbles, low nibble first. Zero means Unknown.
const (
	logUnknown = iota
	logTrace
	logDebug
	logInfo
	logWarn
	logError
	logFatal
	logLevelCount

	LogLevelBlockBytes = 8 << 10
	LogLevelBlockLines = LogLevelBlockBytes * 2
	LogLevelReadBlocks = 16
)

var logLevelNames = [...]string{"Unknown", "TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL"}

type LogLevelCounts [logLevelCount]int

type LogLevelCount struct {
	ID    int
	Label string
	Count int
}

func (c LogLevelCounts) values() map[string]int {
	out := make(map[string]int, len(c))
	for i, count := range c {
		out[strings.ToLower(logLevelNames[i])] = count
	}
	return out
}

func (c LogLevelCounts) Entries() []LogLevelCount {
	out := make([]LogLevelCount, len(c))
	for i, count := range c {
		out[i] = LogLevelCount{i, logLevelNames[i], count}
	}
	return out
}

func (d FileDescriptor) validLogCounts() bool {
	total := 0
	for _, n := range d.LogCounts {
		if n < 0 || n > d.Lines {
			return false
		}
		total += n
	}
	if d.Format != FormatLog {
		return total == 0 && len(d.logBlocks) == 0
	}
	return total == d.Lines
}

func LogLevelLabel(id byte) string {
	if id >= logLevelCount {
		return logLevelNames[0]
	}
	return logLevelNames[id]
}

func logLevel(s string) byte {
	if len(s) < 3 || len(s) > 8 {
		return logUnknown
	}
	switch strings.ToUpper(s) {
	case "TRACE":
		return logTrace
	case "DEBUG":
		return logDebug
	case "INFO":
		return logInfo
	case "WARN", "WARNING":
		return logWarn
	case "ERROR", "ERR":
		return logError
	case "FATAL", "CRITICAL":
		return logFatal
	default:
		return logUnknown
	}
}

// Recognize an explicit clock/date-time prefix without interpreting a timezone.
// A level must be followed by whitespace, a colon, or the end of the line.
var logTimestamp = regexp.MustCompile(`^(?:\[(?:[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt ])?[0-9]{2}:[0-9]{2}:[0-9]{2}(?:[.,][0-9]{1,9})?(?:[Zz]|[+-][0-9]{2}:?[0-9]{2})?\]|(?:[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt ])?[0-9]{2}:[0-9]{2}:[0-9]{2}(?:[.,][0-9]{1,9})?(?:[Zz]|[+-][0-9]{2}:?[0-9]{2})?)[ \t]+`)
var logLeadingLevel = regexp.MustCompile(`^(?:\[([A-Za-z]{3,8})\]|([A-Za-z]{3,8}))(?:[ \t:]|$)`)

func textLogLevel(line []byte) byte {
	if end := logTimestamp.FindIndex(line); end != nil {
		line = line[end[1]:]
	}
	if token := logLeadingLevel.FindSubmatch(line); token != nil {
		if len(token[1]) > 0 {
			return logLevel(string(token[1]))
		}
		return logLevel(string(token[2]))
	}
	return logUnknown
}

func jsonLogLevel(line []byte) byte {
	d := jsontext.NewDecoder(bytes.NewReader(line))
	if _, err := d.ReadToken(); err != nil {
		return logUnknown
	}
	var level byte
	for d.PeekKind() == '"' {
		key, err := d.ReadToken()
		if err != nil {
			return logUnknown
		}
		if key.String() != "level" && key.String() != "severity" {
			if err := d.SkipValue(); err != nil {
				return logUnknown
			}
			continue
		}
		value, err := d.ReadToken()
		if err != nil || value.Kind() != '"' {
			return logUnknown
		}
		n := logLevel(value.String())
		if n == logUnknown || (level != logUnknown && level != n) {
			return logUnknown
		}
		level = n
	}
	if end, err := d.ReadToken(); err != nil || end.Kind() != '}' {
		return logUnknown
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return logUnknown
	}
	return level
}

type logScan struct {
	prefix    [129]byte
	used      int
	candidate bool
	object    bool
	json      bytes.Buffer
	counts    LogLevelCounts
	blocks    map[int][]byte
}

func (s *logScan) add(r rune) {
	if s.candidate && r != ' ' && r != '\t' {
		s.candidate, s.object = false, r == '{'
	}
	if s.object {
		s.json.WriteRune(r)
	}
	if s.used < len(s.prefix) && r < 128 {
		s.prefix[s.used] = byte(r)
		s.used++
	} else if s.used < len(s.prefix) {
		// Preserve a non-ASCII boundary without treating it as a separator.
		s.prefix[s.used] = 0xff
		s.used++
	} else {
		s.prefix[len(s.prefix)-1] = 0xff
	}
}

func (s *logScan) finish(line int) {
	level := byte(logUnknown)
	if s.object {
		level = jsonLogLevel(s.json.Bytes())
	} else if s.used != 0 {
		level = textLogLevel(s.prefix[:s.used])
	}
	s.counts[level]++
	if level != logUnknown {
		block, index := line/LogLevelBlockLines, line%LogLevelBlockLines
		data := s.blocks[block]
		if data == nil {
			data = make([]byte, LogLevelBlockBytes)
			s.blocks[block] = data
		}
		data[index/2] |= level << (4 * (index % 2))
	}
	// Keep small buffers reusable without retaining a large JSON line.
	if s.json.Cap() > 64<<10 {
		s.json = bytes.Buffer{}
	} else {
		s.json.Reset()
	}
	s.used, s.candidate, s.object = 0, true, false
}

func ValidateLog(ctx context.Context, source io.Reader) (FileFacts, error) {
	scan := &logScan{candidate: true, blocks: make(map[int][]byte)}
	facts, err := validateTextSnapshot(ctx, source, scan)
	if err != nil {
		return FileFacts{}, err
	}
	facts.logCounts, facts.logBlocks = scan.counts, scan.blocks
	facts.Stats.LevelCounts = scan.counts.values()
	if scan.counts[logUnknown] > 0 {
		facts.Warnings = append(facts.Warnings, FileFinding{Code: "unknown_log_levels", Field: "file",
			Fix: "review the Unknown count for unclassified lines, including continuations"})
	}
	return facts, nil
}
