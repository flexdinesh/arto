// Package chart validates the arto-chart subset of Vega-Lite and draws it as
// a self-contained SVG. It is pure: JSON in, a Spec, SVG and table rows out.
// Colours are CSS classes, never attributes, so the page theme styles them.
package chart

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits a chart spec must meet. The posting guide states them.
const (
	MaxRows             = 500
	MaxSeries           = 6
	MaxFieldsPerRow     = 20
	MaxTitleRunes       = 200
	MaxDescriptionRunes = 500
	MaxAxisTitleRunes   = 100
	MaxAbsValue         = 1e15
)

const (
	markBar   = "bar"
	markLine  = "line"
	markArea  = "area"
	markPoint = "point"

	typeNominal      = "nominal"
	typeOrdinal      = "ordinal"
	typeQuantitative = "quantitative"
	typeTemporal     = "temporal"
)

var (
	topKeys      = []string{"$schema", "data", "description", "encoding", "height", "mark", "title", "width"}
	dataKeys     = []string{"values"}
	markKeys     = []string{"type"}
	encodingKeys = []string{"color", "x", "y"}
	channelKeys  = []string{"field", "title", "type"}
	marks        = []string{markBar, markLine, markArea, markPoint}
	xTypes       = []string{typeNominal, typeOrdinal, typeQuantitative, typeTemporal}
	timeLayouts  = []string{"2006", "2006-01", "2006-01-02", time.RFC3339}
)

// ValidationError names the spec field at fault with a complete message.
type ValidationError struct{ Field, Message string }

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, message string) error { return &ValidationError{field, message} }

// Channel maps a data field to the x or y position or to series colour.
type Channel struct {
	Field string
	Type  string
	Title string
}

// Label is the channel's axis or legend title: its title, else its field.
func (c Channel) Label() string {
	if c.Title != "" {
		return c.Title
	}
	return c.Field
}

// Spec is a validated chart. Color.Field is empty for a single series.
type Spec struct {
	Title       string
	Description string
	Mark        string
	X, Y, Color Channel

	rows   []row
	series []string // distinct colour values in first-appearance order
}

type row struct {
	x      string  // x as written, for labels and the table
	xKey   string  // identity of x: grouping and duplicate detection
	xNum   float64 // quantitative value, or Unix seconds when temporal
	color  string  // colour value as written
	series int
	y      float64
	hasY   bool   // false: null y, a gap
	yText  string // y as written
}

// Series returns the colour values in legend order; nil without colour.
func (s Spec) Series() []string { return slices.Clone(s.series) }

// Column is one data-table column.
type Column struct {
	Title   string
	Numeric bool
}

// Table is the chart's data as a table: the encoded fields, rows in data
// order, values as written (null is empty).
type Table struct {
	Columns []Column
	Rows    [][]string
}

// Table returns the encoded data for the chart's text fallback.
func (s Spec) Table() Table {
	color := s.Color.Field != "" && s.Color.Field != s.X.Field
	t := Table{Columns: []Column{{s.X.Label(), s.X.Type == typeQuantitative}}}
	if color {
		t.Columns = append(t.Columns, Column{s.Color.Label(), false})
	}
	t.Columns = append(t.Columns, Column{s.Y.Label(), true})
	for _, r := range s.rows {
		cells := []string{r.x}
		if color {
			cells = append(cells, r.color)
		}
		t.Rows = append(t.Rows, append(cells, r.yText))
	}
	return t
}

// Parse decodes one JSON chart spec strictly: unknown keys, missing fields,
// wrong types and data that cannot be drawn faithfully are errors.
func Parse(source string) (Spec, error) {
	var s Spec
	var top map[string]json.RawMessage
	dec := json.NewDecoder(strings.NewReader(source))
	if err := dec.Decode(&top); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || errors.Is(err, io.ErrUnexpectedEOF) {
			return s, invalid("json", "fix the JSON syntax and provide one chart object")
		}
		return s, invalid("json", "expected one JSON object")
	}
	if top == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		return s, invalid("json", "expected one JSON object")
	}
	if err := onlyKeys("", top, topKeys); err != nil {
		return s, err
	}

	title, err := text("title", top["title"])
	if err != nil {
		return s, err
	}
	s.Title = strings.TrimSpace(title)
	if s.Title == "" || utf8.RuneCountInString(s.Title) > MaxTitleRunes || strings.ContainsAny(s.Title, "\r\n") {
		return s, invalid("title", fmt.Sprintf("required: one line, 1-%d characters", MaxTitleRunes))
	}
	desc, err := text("description", top["description"])
	if err != nil {
		return s, err
	}
	s.Description = strings.TrimSpace(desc)
	if utf8.RuneCountInString(s.Description) > MaxDescriptionRunes {
		return s, invalid("description", fmt.Sprintf("must be plain text, at most %d characters", MaxDescriptionRunes))
	}
	if s.Mark, err = parseMark(top["mark"]); err != nil {
		return s, err
	}
	if err := s.parseEncoding(top["encoding"]); err != nil {
		return s, err
	}
	rows, err := parseValues(top["data"])
	if err != nil {
		return s, err
	}
	return s, s.bind(rows)
}

func parseMark(raw json.RawMessage) (string, error) {
	const want = `must be "bar", "line", "area" or "point", as a string or {"type": "bar"}`
	if raw == nil {
		return "", invalid("mark", "required: "+want)
	}
	field := "mark"
	var mark string
	if err := json.Unmarshal(raw, &mark); err != nil {
		m, err := object("mark", raw, markKeys)
		if err != nil {
			return "", err
		}
		field = "mark.type"
		if mark, err = text(field, m["type"]); err != nil {
			return "", err
		}
	}
	if !slices.Contains(marks, mark) {
		return "", invalid(field, want)
	}
	return mark, nil
}

func (s *Spec) parseEncoding(raw json.RawMessage) error {
	if raw == nil {
		return invalid("encoding", `required: an object with "x" and "y" channels`)
	}
	enc, err := object("encoding", raw, encodingKeys)
	if err != nil {
		return err
	}
	if s.X, err = channel("encoding.x", enc["x"], xTypes, true); err != nil {
		return err
	}
	if s.Y, err = channel("encoding.y", enc["y"], []string{typeQuantitative}, true); err != nil {
		return err
	}
	if s.Color, err = channel("encoding.color", enc["color"], []string{typeNominal}, false); err != nil {
		return err
	}
	if s.Y.Field == s.X.Field || s.Y.Field == s.Color.Field {
		return invalid("encoding.y.field", "must differ from the x and color fields")
	}
	if s.Mark == markBar && s.X.Type == typeQuantitative {
		return invalid("encoding.x.type", `bar charts need a nominal, ordinal or temporal x; use mark "line" or "point" for a quantitative x`)
	}
	return nil
}

func channel(path string, raw json.RawMessage, types []string, required bool) (Channel, error) {
	var c Channel
	if raw == nil {
		if required {
			return c, invalid(path, `required: {"field": "...", "type": "..."}`)
		}
		return c, nil
	}
	m, err := object(path, raw, channelKeys)
	if err != nil {
		return c, err
	}
	if c.Field, err = text(path+".field", m["field"]); err != nil {
		return c, err
	}
	if c.Field == "" {
		return c, invalid(path+".field", "required: the name of a field in the data.values rows")
	}
	if c.Type, err = text(path+".type", m["type"]); err != nil {
		return c, err
	}
	if !slices.Contains(types, c.Type) {
		return c, invalid(path+".type", "must be "+quoteList(types))
	}
	title, err := text(path+".title", m["title"])
	if err != nil {
		return c, err
	}
	c.Title = strings.TrimSpace(title)
	if utf8.RuneCountInString(c.Title) > MaxAxisTitleRunes || strings.ContainsAny(c.Title, "\r\n") {
		return c, invalid(path+".title", fmt.Sprintf("must be one line, at most %d characters", MaxAxisTitleRunes))
	}
	return c, nil
}

func parseValues(raw json.RawMessage) ([]map[string]any, error) {
	rowsMessage := fmt.Sprintf("required: an array of 1-%d row objects; aggregate larger data before charting", MaxRows)
	if raw == nil {
		return nil, invalid("data", `required: {"values": [...]}`)
	}
	data, err := object("data", raw, dataKeys)
	if err != nil {
		return nil, err
	}
	var values []json.RawMessage
	if err := json.Unmarshal(data["values"], &values); err != nil || len(values) == 0 || len(values) > MaxRows {
		return nil, invalid("data.values", rowsMessage)
	}
	rows := make([]map[string]any, len(values))
	for i, v := range values {
		path := fmt.Sprintf("data.values[%d]", i)
		dec := json.NewDecoder(bytes.NewReader(v))
		dec.UseNumber()
		if err := dec.Decode(&rows[i]); err != nil || rows[i] == nil {
			return nil, invalid(path, "each row must be an object")
		}
		if len(rows[i]) > MaxFieldsPerRow {
			return nil, invalid(path, fmt.Sprintf("at most %d fields per row", MaxFieldsPerRow))
		}
		for _, k := range slices.Sorted(maps.Keys(rows[i])) {
			switch rows[i][k].(type) {
			case string, json.Number, bool, nil:
			default:
				return nil, invalid(path+"."+k, "values must be a string, number, boolean or null")
			}
		}
	}
	return rows, nil
}

// bind checks the rows against the encoding and keeps what drawing needs.
func (s *Spec) bind(rows []map[string]any) error {
	numberMessage := fmt.Sprintf("numbers between %g and %g", -MaxAbsValue, MaxAbsValue)
	seen := map[string]int{}
	seriesIndex := map[string]int{}
	for i, values := range rows {
		path := fmt.Sprintf("data.values[%d]", i)
		get := func(c Channel, name string) (any, error) {
			v, ok := values[c.Field]
			if !ok {
				return nil, invalid(path, fmt.Sprintf("missing the field configured in encoding.%s", name))
			}
			return v, nil
		}
		var r row
		xv, err := get(s.X, "x")
		if err != nil {
			return err
		}
		xPath := path + "." + s.X.Field
		switch s.X.Type {
		case typeQuantitative:
			n, written, ok := number(xv)
			if !ok {
				return invalid(xPath, "encoding.x is quantitative, so values must be "+numberMessage)
			}
			r.x, r.xNum, r.xKey = written, n, strconv.FormatFloat(n, 'g', -1, 64)
		case typeTemporal:
			str, _ := xv.(string)
			t, ok := parseTime(str)
			if !ok {
				return invalid(xPath, `encoding.x is temporal, so values must be date strings: "YYYY", "YYYY-MM", "YYYY-MM-DD" or RFC 3339 ("2026-10-31T09:30:00Z")`)
			}
			r.x, r.xNum, r.xKey = str, float64(t.Unix())+float64(t.Nanosecond())/1e9, t.UTC().Format(time.RFC3339Nano)
		default:
			label, ok := label(xv)
			if !ok {
				return invalid(xPath, "encoding.x values must not be null")
			}
			r.x, r.xKey = label, label
		}

		yv, err := get(s.Y, "y")
		if err != nil {
			return err
		}
		if yv != nil {
			n, written, ok := number(yv)
			if !ok {
				return invalid(path+"."+s.Y.Field, "encoding.y is quantitative, so values must be "+numberMessage+", or null for a gap")
			}
			r.y, r.hasY, r.yText = n, true, written
		}

		if s.Color.Field != "" {
			cv, err := get(s.Color, "color")
			if err != nil {
				return err
			}
			label, ok := label(cv)
			if !ok {
				return invalid(path+"."+s.Color.Field, "encoding.color values must not be null")
			}
			idx, ok := seriesIndex[label]
			if !ok {
				if len(s.series) == MaxSeries {
					return invalid("encoding.color", fmt.Sprintf("at most %d series; filter or group the data by the color field", MaxSeries))
				}
				idx = len(s.series)
				seriesIndex[label] = idx
				s.series = append(s.series, label)
			}
			r.color, r.series = label, idx
		}

		key := r.xKey + "\x00" + strconv.Itoa(r.series)
		if prev, dup := seen[key]; dup {
			fields := "encoding.x"
			if s.Color.Field != "" && s.Color.Field != s.X.Field {
				fields += " and encoding.color"
			}
			return invalid("data.values", fmt.Sprintf("rows %d and %d share the same values for %s. Aggregate to one row per combination before charting", prev, i, fields))
		}
		seen[key] = i
		s.rows = append(s.rows, r)
	}
	return nil
}

// object decodes a nested JSON object and rejects keys outside allowed.
func object(path string, raw json.RawMessage, allowed []string) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, invalid(path, "must be an object with keys: "+strings.Join(allowed, ", "))
	}
	return m, onlyKeys(path, m, allowed)
}

func onlyKeys(path string, m map[string]json.RawMessage, allowed []string) error {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !slices.Contains(allowed, k) {
			field := k
			if path != "" {
				field = path + "." + k
			}
			return invalid(field, "unsupported key; supported keys are "+strings.Join(allowed, ", "))
		}
	}
	return nil
}

// text decodes an optional string; absent and null are empty.
func text(path string, raw json.RawMessage) (string, error) {
	var s string
	if raw == nil {
		return s, nil
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, invalid(path, "must be a string")
	}
	return s, nil
}

// number returns a JSON number's value and its text as written.
func number(v any) (float64, string, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, "", false
	}
	f, err := strconv.ParseFloat(n.String(), 64)
	return f, n.String(), err == nil && math.Abs(f) <= MaxAbsValue
}

// label formats a scalar as written; null has no label.
func label(v any) (string, bool) {
	switch v := v.(type) {
	case string:
		return v, true
	case json.Number:
		return v.String(), true
	case bool:
		return strconv.FormatBool(v), true
	}
	return "", false
}

func parseTime(s string) (time.Time, bool) {
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func quoteList(items []string) string {
	q := make([]string, len(items))
	for i, it := range items {
		q[i] = strconv.Quote(it)
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " or " + q[len(q)-1]
}
