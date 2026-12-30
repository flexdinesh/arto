package chart

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// spec builds a chart source from a base bar chart with overrides; a nil
// override value deletes the key.
func spec(t *testing.T, overrides map[string]any) string {
	t.Helper()
	m := map[string]any{
		"$schema": "https://vega.github.io/schema/vega-lite/v5.json",
		"width":   400,
		"title":   "Deploys per week",
		"data": map[string]any{"values": []any{
			map[string]any{"week": "2026-10-05", "team": "API", "deploys": 4},
			map[string]any{"week": "2026-10-05", "team": "Web", "deploys": 2},
			map[string]any{"week": "2026-10-12", "team": "API", "deploys": 3},
			map[string]any{"week": "2026-10-12", "team": "Web", "deploys": 5},
		}},
		"mark": "bar",
		"encoding": map[string]any{
			"x":     map[string]any{"field": "week", "type": "temporal", "title": "Week"},
			"y":     map[string]any{"field": "deploys", "type": "quantitative"},
			"color": map[string]any{"field": "team", "type": "nominal"},
		},
	}
	for k, v := range overrides {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func rows(n int, row func(i int) map[string]any) map[string]any {
	values := make([]any, n)
	for i := range values {
		values[i] = row(i)
	}
	return map[string]any{"values": values}
}

func enc(x, y, color map[string]any) map[string]any {
	e := map[string]any{"x": x, "y": y}
	if color != nil {
		e["color"] = color
	}
	return e
}

func mustParse(t *testing.T, src string) Spec {
	t.Helper()
	s, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return s
}

func TestParseValid(t *testing.T) {
	t.Parallel()
	s := mustParse(t, spec(t, map[string]any{"description": "  API deploys most.  "}))
	if s.Title != "Deploys per week" || s.Description != "API deploys most." || s.Mark != "bar" {
		t.Errorf("spec = %+v", s)
	}
	if s.X != (Channel{"week", "temporal", "Week"}) || s.Y.Label() != "deploys" || s.Color.Field != "team" {
		t.Errorf("channels = %+v %+v %+v", s.X, s.Y, s.Color)
	}
	if got := s.Series(); strings.Join(got, ",") != "API,Web" {
		t.Errorf("series = %v", got)
	}
	// The mark may be an object.
	if s := mustParse(t, spec(t, map[string]any{"mark": map[string]any{"type": "line"}})); s.Mark != "line" {
		t.Errorf("mark = %q", s.Mark)
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()
	nominal := map[string]any{"field": "week", "type": "nominal"}
	y := map[string]any{"field": "deploys", "type": "quantitative"}
	cases := []struct {
		name, src, field, message string
	}{
		{"not json", "{", "json", "fix the JSON syntax"},
		{"two objects", spec(t, nil) + "{}", "json", "expected one JSON object"},
		{"array", "[]", "json", "expected one JSON object"},
		{"null", "null", "json", "expected one JSON object"},
		{"unknown top key", spec(t, map[string]any{"transform": []any{}}), "transform", "unsupported key; supported keys are $schema, data, description, encoding, height, mark, title, width"},
		{"missing title", spec(t, map[string]any{"title": nil}), "title", "required: one line, 1-200 characters"},
		{"blank title", spec(t, map[string]any{"title": "  "}), "title", "required: one line, 1-200 characters"},
		{"long title", spec(t, map[string]any{"title": strings.Repeat("é", MaxTitleRunes+1)}), "title", "1-200 characters"},
		{"multiline title", spec(t, map[string]any{"title": "a\nb"}), "title", "one line"},
		{"title type", spec(t, map[string]any{"title": 3}), "title", "must be a string"},
		{"long description", spec(t, map[string]any{"description": strings.Repeat("d", MaxDescriptionRunes+1)}), "description", "must be plain text, at most 500 characters"},
		{"missing data", spec(t, map[string]any{"data": nil}), "data", `required: {"values": [...]}`},
		{"data url", spec(t, map[string]any{"data": map[string]any{"url": "https://example.com/x.json"}}), "data.url", "supported keys are values"},
		{"empty values", spec(t, map[string]any{"data": map[string]any{"values": []any{}}}), "data.values", "1-500 row objects"},
		{"too many rows", spec(t, map[string]any{"data": rows(MaxRows+1, func(i int) map[string]any { return map[string]any{"week": fmt.Sprint(i), "deploys": i} })}), "data.values", fmt.Sprintf("1-%d row objects; aggregate larger data before charting", MaxRows)},
		{"row not object", spec(t, map[string]any{"data": map[string]any{"values": []any{1}}}), "data.values[0]", "each row must be an object"},
		{"too many fields", spec(t, map[string]any{"data": rows(1, func(int) map[string]any {
			r := map[string]any{}
			for i := range MaxFieldsPerRow + 1 {
				r[fmt.Sprint("f", i)] = i
			}
			return r
		})}), "data.values[0]", "at most 20 fields per row"},
		{"nested value", spec(t, map[string]any{"data": map[string]any{"values": []any{map[string]any{"week": "2026", "deploys": []any{1}}}}}), "data.values[0].deploys", "values must be a string, number, boolean or null"},
		{"missing mark", spec(t, map[string]any{"mark": nil}), "mark", `required: must be "bar", "line", "area" or "point"`},
		{"unknown mark", spec(t, map[string]any{"mark": "pie"}), "mark", `must be "bar", "line", "area" or "point"`},
		{"unknown mark object", spec(t, map[string]any{"mark": map[string]any{"type": "rect"}}), "mark.type", `must be "bar"`},
		{"mark object key", spec(t, map[string]any{"mark": map[string]any{"type": "bar", "tooltip": true}}), "mark.tooltip", "supported keys are type"},
		{"missing encoding", spec(t, map[string]any{"encoding": nil}), "encoding", "required"},
		{"encoding key", spec(t, map[string]any{"encoding": map[string]any{"x": nominal, "y": y, "size": y}}), "encoding.size", "supported keys are color, x, y"},
		{"channel key", spec(t, map[string]any{"encoding": enc(map[string]any{"field": "week", "type": "nominal", "sort": "-y"}, y, nil)}), "encoding.x.sort", "supported keys are field, title, type"},
		{"missing x", spec(t, map[string]any{"encoding": map[string]any{"y": y}}), "encoding.x", "required"},
		{"missing field", spec(t, map[string]any{"encoding": enc(map[string]any{"type": "nominal"}, y, nil)}), "encoding.x.field", "required: the name of a field in the data.values rows"},
		{"x type", spec(t, map[string]any{"encoding": enc(map[string]any{"field": "week", "type": "geojson"}, y, nil)}), "encoding.x.type", `must be "nominal", "ordinal", "quantitative" or "temporal"`},
		{"y type", spec(t, map[string]any{"encoding": enc(nominal, map[string]any{"field": "deploys", "type": "nominal"}, nil)}), "encoding.y.type", `must be "quantitative"`},
		{"color type", spec(t, map[string]any{"encoding": enc(nominal, y, map[string]any{"field": "team", "type": "quantitative"})}), "encoding.color.type", `must be "nominal"`},
		{"long axis title", spec(t, map[string]any{"encoding": enc(map[string]any{"field": "week", "type": "nominal", "title": strings.Repeat("t", MaxAxisTitleRunes+1)}, y, nil)}), "encoding.x.title", "at most 100 characters"},
		{"same field", spec(t, map[string]any{"encoding": enc(map[string]any{"field": "deploys", "type": "nominal"}, y, nil)}), "encoding.y.field", "must differ"},
		{"quantitative bar", spec(t, map[string]any{"encoding": enc(map[string]any{"field": "deploys2", "type": "quantitative"}, y, nil)}), "encoding.x.type", "bar charts need a nominal, ordinal or temporal x"},
		{"absent field", spec(t, map[string]any{"encoding": enc(map[string]any{"field": "day", "type": "nominal"}, y, nil)}), "data.values[0]", `missing the field configured in encoding.x`},
		{"absent color", spec(t, map[string]any{"encoding": enc(nominal, y, map[string]any{"field": "squad", "type": "nominal"})}), "data.values[0]", `missing the field configured in encoding.color`},
		{"null x", spec(t, map[string]any{"encoding": enc(nominal, y, nil), "data": map[string]any{"values": []any{map[string]any{"week": nil, "deploys": 1}}}}), "data.values[0].week", "must not be null"},
		{"string y", spec(t, map[string]any{"encoding": enc(nominal, y, nil), "data": map[string]any{"values": []any{map[string]any{"week": "a", "deploys": "3"}}}}), "data.values[0].deploys", "encoding.y is quantitative, so values must be numbers between -1e+15 and 1e+15, or null for a gap"},
		{"huge y", spec(t, map[string]any{"encoding": enc(nominal, y, nil), "data": map[string]any{"values": []any{map[string]any{"week": "a", "deploys": 1e16}}}}), "data.values[0].deploys", "numbers between"},
		{"bad date", spec(t, map[string]any{"data": map[string]any{"values": []any{map[string]any{"week": "10/05/2026", "team": "API", "deploys": 1}}}}), "data.values[0].week", `"YYYY", "YYYY-MM", "YYYY-MM-DD" or RFC 3339`},
		{"numeric date", spec(t, map[string]any{"data": map[string]any{"values": []any{map[string]any{"week": 2026, "team": "API", "deploys": 1}}}}), "data.values[0].week", "temporal"},
		{"null color", spec(t, map[string]any{"data": map[string]any{"values": []any{map[string]any{"week": "2026", "team": nil, "deploys": 1}}}}), "data.values[0].team", "must not be null"},
		{"too many series", spec(t, map[string]any{"data": rows(MaxSeries+1, func(i int) map[string]any {
			return map[string]any{"week": "2026", "team": fmt.Sprint("t", i), "deploys": i}
		})}), "encoding.color", fmt.Sprintf("at most %d series", MaxSeries)},
		{"duplicate pair", spec(t, map[string]any{"data": map[string]any{"values": []any{
			map[string]any{"week": "2026-10", "team": "API", "deploys": 1},
			map[string]any{"week": "2026-10-01", "team": "Web", "deploys": 1},
			map[string]any{"week": "2026-10-01T00:00:00Z", "team": "API", "deploys": 2},
		}}}), "data.values", `rows 0 and 2 share the same values for encoding.x and encoding.color`},
		{"duplicate x", spec(t, map[string]any{"encoding": enc(nominal, y, nil), "data": map[string]any{"values": []any{
			map[string]any{"week": "a", "deploys": 1}, map[string]any{"week": "a", "deploys": 2},
		}}}), "data.values", `rows 0 and 1 share the same values for encoding.x`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(c.src)
			ve, ok := errors.AsType[*ValidationError](err)
			if !ok {
				t.Fatalf("err = %v, want *ValidationError", err)
			}
			if ve.Field != c.field || !strings.Contains(ve.Message, c.message) {
				t.Errorf("err = %q, want field %q with %q", ve.Error(), c.field, c.message)
			}
		})
	}
}

func TestTemporalFormats(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"2026", "2026-10", "2026-10-31", "2026-10-31T09:30:00Z", "2026-10-31T09:30:00.5+02:00"} {
		src := spec(t, map[string]any{"mark": "line", "encoding": enc(map[string]any{"field": "at", "type": "temporal"}, map[string]any{"field": "n", "type": "quantitative"}, nil),
			"data": map[string]any{"values": []any{map[string]any{"at": v, "n": 1}}}})
		if _, err := Parse(src); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
}

func TestTableKeepsDataOrderAndText(t *testing.T) {
	t.Parallel()
	s := mustParse(t, spec(t, map[string]any{
		"mark":     "line",
		"encoding": enc(map[string]any{"field": "size", "type": "quantitative", "title": "Size (KiB)"}, map[string]any{"field": "ms", "type": "quantitative"}, map[string]any{"field": "codec", "type": "nominal"}),
		"data": map[string]any{"values": []any{
			map[string]any{"size": 64, "codec": "zstd", "ms": 1.50},
			map[string]any{"size": 8, "codec": "gzip", "ms": nil, "ignored": true},
		}},
	}))
	got := s.Table()
	want := Table{
		Columns: []Column{{"Size (KiB)", true}, {"codec", false}, {"ms", true}},
		Rows:    [][]string{{"64", "zstd", "1.5"}, {"8", "gzip", ""}},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("table = %+v, want %+v", got, want)
	}
	// Colour by the x field adds no duplicate column.
	same := mustParse(t, spec(t, map[string]any{"encoding": enc(map[string]any{"field": "team", "type": "nominal"}, map[string]any{"field": "deploys", "type": "quantitative"}, map[string]any{"field": "team", "type": "nominal"}),
		"data": map[string]any{"values": []any{map[string]any{"team": "API", "deploys": 1}}}}))
	if cols := same.Table().Columns; len(cols) != 2 {
		t.Errorf("columns = %+v", cols)
	}
}

var (
	rectRe   = regexp.MustCompile(`<rect class="post-chart__bar" x="([^"]+)" y="([^"]+)" width="([^"]+)" height="([^"]+)"/>`)
	groupRe  = regexp.MustCompile(`<g class="post-chart__s(\d)">(.*?)</g>`)
	colourRe = regexp.MustCompile(`(?i)#[0-9a-f]{3,8}\b|\b(rgb|hsl|oklch)a?\(|\b(fill|stroke|color|style)=`)
)

func TestStackedBarsSumPerX(t *testing.T) {
	t.Parallel()
	s := mustParse(t, spec(t, nil))
	svg := Render(s, Options{IDPrefix: "c1"})
	p := newPlot(s)
	// Week 2026-10-12: API 3 then Web 5 stacked on it, reaching 8.
	if p.lo[1][0] != 0 || p.hi[1][0] != 3 || p.lo[1][1] != 3 || p.hi[1][1] != 8 {
		t.Errorf("stack = lo %v hi %v", p.lo, p.hi)
	}
	if p.yTicks[0] != 0 || p.yTicks[len(p.yTicks)-1] < 8 {
		t.Errorf("y ticks = %v, want 0 to at least 8", p.yTicks)
	}
	groups := groupRe.FindAllStringSubmatch(svg, -1)
	if len(groups) != 2 || groups[0][1] != "1" || groups[1][1] != "2" {
		t.Fatalf("series groups = %v", groups)
	}
	// Each bar of the second series sits on top of the first one's bar.
	api, web := rectRe.FindAllStringSubmatch(groups[0][2], -1), rectRe.FindAllStringSubmatch(groups[1][2], -1)
	if len(api) != 2 || len(web) != 2 {
		t.Fatalf("bars = %d %d", len(api), len(web))
	}
	for i := range api {
		var apiY, apiH, webY, webH float64
		fmt.Sscan(api[i][2], &apiY)
		fmt.Sscan(api[i][4], &apiH)
		fmt.Sscan(web[i][2], &webY)
		fmt.Sscan(web[i][4], &webH)
		if diff := webY + webH - apiY; diff > 0.15 || diff < -0.15 {
			t.Errorf("bar %d: web ends at %v, api starts at %v", i, webY+webH, apiY)
		}
		if api[i][1] != web[i][1] {
			t.Errorf("bar %d: stacked bars at different x: %s %s", i, api[i][1], web[i][1])
		}
	}
}

func TestNegativeValuesStackBelowZero(t *testing.T) {
	t.Parallel()
	s := mustParse(t, spec(t, map[string]any{"data": map[string]any{"values": []any{
		map[string]any{"week": "2026", "team": "A", "deploys": 2},
		map[string]any{"week": "2026", "team": "B", "deploys": -3},
		map[string]any{"week": "2026", "team": "C", "deploys": -1},
	}}}))
	p := newPlot(s)
	if p.lo[0][1] != -3 || p.hi[0][1] != 0 || p.lo[0][2] != -4 || p.hi[0][2] != -3 {
		t.Errorf("stack = lo %v hi %v", p.lo, p.hi)
	}
	if p.yTicks[0] > -4 || p.yTicks[len(p.yTicks)-1] < 2 {
		t.Errorf("y ticks = %v", p.yTicks)
	}
}

func TestLinesAreSeparateSeriesWithGaps(t *testing.T) {
	t.Parallel()
	s := mustParse(t, spec(t, map[string]any{
		"mark": "line",
		"data": map[string]any{"values": []any{
			map[string]any{"week": "2026-01", "team": "API", "deploys": 4},
			map[string]any{"week": "2026-02", "team": "API", "deploys": nil},
			map[string]any{"week": "2026-03", "team": "API", "deploys": 6},
			map[string]any{"week": "2026-04", "team": "API", "deploys": 7},
			map[string]any{"week": "2026-01", "team": "Web", "deploys": 10},
			map[string]any{"week": "2026-03", "team": "Web", "deploys": 12},
		}},
	}))
	p := newPlot(s)
	if p.stacked || p.yTicks[len(p.yTicks)-1] < 12 || p.yTicks[len(p.yTicks)-1] > 15 {
		t.Errorf("lines must not stack: ticks %v", p.yTicks)
	}
	svg := Render(s, Options{})
	groups := groupRe.FindAllStringSubmatch(svg, -1)
	if len(groups) != 2 {
		t.Fatalf("groups = %d", len(groups))
	}
	// API: the null splits it into a lone point and a two-point line.
	if strings.Count(groups[0][2], `class="post-chart__line"`) != 1 || strings.Count(groups[0][2], `class="post-chart__point"`) != 1 {
		t.Errorf("API series = %s", groups[0][2])
	}
	// Web has no 2026-02 row at all, so its line connects across.
	if strings.Count(groups[1][2], `class="post-chart__line"`) != 1 {
		t.Errorf("Web series = %s", groups[1][2])
	}
}

func TestAreasStackAndPointsDraw(t *testing.T) {
	t.Parallel()
	area := mustParse(t, spec(t, map[string]any{"mark": "area"}))
	if p := newPlot(area); !p.stacked || p.hi[1][1] != 8 {
		t.Errorf("area does not stack: %v", p.hi)
	}
	if n := strings.Count(Render(area, Options{}), `class="post-chart__area"`); n != 2 {
		t.Errorf("areas = %d", n)
	}
	pts := mustParse(t, spec(t, map[string]any{"mark": "point"}))
	if n := strings.Count(Render(pts, Options{}), `class="post-chart__point"`); n != 4 {
		t.Errorf("points = %d", n)
	}
	single := mustParse(t, spec(t, map[string]any{"mark": "area", "encoding": enc(map[string]any{"field": "week", "type": "ordinal"}, map[string]any{"field": "deploys", "type": "quantitative"}, nil),
		"data": map[string]any{"values": []any{map[string]any{"week": "a", "deploys": 1}, map[string]any{"week": "b", "deploys": 3}}}}))
	if n := strings.Count(Render(single, Options{}), `class="post-chart__area"`); n != 1 {
		t.Errorf("single area = %d", n)
	}
}

func TestSVGStructureHasNoColours(t *testing.T) {
	t.Parallel()
	s := mustParse(t, spec(t, map[string]any{"description": "API leads."}))
	svg := Render(s, Options{IDPrefix: "chart-3"})
	for _, want := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg" class="post-chart__svg" viewBox="0 0 640 360"`,
		`role="img" aria-labelledby="chart-3-title" aria-describedby="chart-3-desc"`,
		`<title id="chart-3-title">Deploys per week</title>`,
		`<desc id="chart-3-desc">Bar chart of deploys by Week, stacked by team. API leads.</desc>`,
		`class="post-chart__s1"`, `class="post-chart__s2"`, `class="post-chart__grid"`, `class="post-chart__axis"`,
		`class="post-chart__tick"`, `>Week</text>`, `>deploys</text>`, `>2026-10-05</text>`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("missing %q in %s", want, svg)
		}
	}
	if m := colourRe.FindString(svg); m != "" {
		t.Errorf("SVG carries colour %q: %s", m, svg)
	}
	if regexp.MustCompile(`<svg[^>]* (width|height)=`).MatchString(svg) {
		t.Error("SVG has a fixed size; it must scale by viewBox")
	}
}

func TestLabelsAreEscaped(t *testing.T) {
	t.Parallel()
	s := mustParse(t, spec(t, map[string]any{
		"title":       `<script>alert(1)</script>`,
		"description": `"quoted" & <b>`,
		"encoding":    enc(map[string]any{"field": "<x>", "type": "nominal"}, map[string]any{"field": "y", "type": "quantitative", "title": `</text><script>`}, map[string]any{"field": "c", "type": "nominal"}),
		"data":        map[string]any{"values": []any{map[string]any{"<x>": "<script>alert(2)</script>", "y": 1, "c": "<img src=x>"}}},
	}))
	svg := Render(s, Options{IDPrefix: `"><script>`})
	if strings.Contains(svg, "<script") || strings.Contains(svg, "<img") || strings.Contains(svg, "<b>") || strings.Contains(svg, `"><script`) {
		t.Fatalf("unescaped text: %s", svg)
	}
	for _, want := range []string{"&lt;script&gt;alert(1)&lt;/script&gt;", "&lt;x&gt;", "&lt;script&gt;alert(2)", "&lt;/text&gt;&lt;script&gt;", "&#34;quoted&#34; &amp; &lt;b&gt;"} {
		if !strings.Contains(svg, want) {
			t.Errorf("missing escaped %q", want)
		}
	}
}

func TestCrowdedLabelsRotateAndThin(t *testing.T) {
	t.Parallel()
	few := mustParse(t, spec(t, map[string]any{"encoding": enc(map[string]any{"field": "k", "type": "nominal"}, map[string]any{"field": "v", "type": "quantitative"}, nil),
		"data": rows(4, func(i int) map[string]any { return map[string]any{"k": fmt.Sprint("k", i), "v": i} })}))
	if p := newPlot(few); p.rotate || len(p.xTicks) != 4 {
		t.Errorf("short labels: rotate=%v ticks=%d", p.rotate, len(p.xTicks))
	}
	many := mustParse(t, spec(t, map[string]any{"encoding": enc(map[string]any{"field": "k", "type": "ordinal"}, map[string]any{"field": "v", "type": "quantitative"}, nil),
		"data": rows(MaxRows, func(i int) map[string]any {
			return map[string]any{"k": fmt.Sprintf("a rather long category name %d", i), "v": i}
		})}))
	p := newPlot(many)
	if !p.rotate || p.every < 2 || len(p.xTicks) >= MaxRows {
		t.Fatalf("crowded labels: rotate=%v every=%d ticks=%d", p.rotate, p.every, len(p.xTicks))
	}
	for _, tk := range p.xTicks {
		if n := len([]rune(tk.label)); n > maxRotRunes {
			t.Errorf("rotated label %q has %d runes", tk.label, n)
		}
	}
	if svg := Render(many, Options{}); !strings.Contains(svg, `transform="rotate(-45 `) {
		t.Error("crowded labels not rotated")
	}
	// Continuous x labels never overlap.
	dense := mustParse(t, spec(t, map[string]any{"mark": "line", "encoding": enc(map[string]any{"field": "d", "type": "temporal"}, map[string]any{"field": "v", "type": "quantitative"}, nil),
		"data": rows(200, func(i int) map[string]any {
			return map[string]any{"d": fmt.Sprintf("2026-%02d-%02d", i/28+1, i%28+1), "v": i}
		})}))
	dp := newPlot(dense)
	extent := func(tk tick) (float64, float64) {
		x, w := dp.xPx(tk.pos), textWidth(tk.label)
		switch tk.anchor {
		case "start":
			return x, x + w
		case "end":
			return x - w, x
		}
		return x - w/2, x + w/2
	}
	if len(dp.xTicks) < 3 {
		t.Fatalf("ticks = %v", dp.xTicks)
	}
	for i, tk := range dp.xTicks {
		from, to := extent(tk)
		if from < dp.x0 || to > dp.x1 {
			t.Errorf("label %q spans %v-%v outside the plot %v-%v", tk.label, from, to, dp.x0, dp.x1)
		}
		if i > 0 {
			if _, prevTo := extent(dp.xTicks[i-1]); from < prevTo {
				t.Errorf("labels %q and %q overlap", dp.xTicks[i-1].label, tk.label)
			}
		}
	}
}

func TestNiceTicksAndNumbers(t *testing.T) {
	t.Parallel()
	ticks, decimals := niceTicks(0, 8, 5)
	if fmt.Sprint(ticks) != "[0 2 4 6 8]" || decimals != 0 {
		t.Errorf("ticks = %v %d", ticks, decimals)
	}
	ticks, decimals = niceTicks(0, 0.7, 5)
	if fmt.Sprint(ticks) != "[0 0.2 0.4 0.6000000000000001 0.8]" || decimals != 1 {
		t.Errorf("ticks = %v %d", ticks, decimals)
	}
	for v, want := range map[float64]string{1234567: "1,234,567", -1500: "-1,500", -0.00001: "0", 12: "12"} {
		if got := formatNumber(v, 0); got != want {
			t.Errorf("formatNumber(%v) = %q, want %q", v, got, want)
		}
	}
	if got := formatNumber(0.6000000000000001, 1); got != "0.6" {
		t.Errorf("formatNumber = %q", got)
	}
}
