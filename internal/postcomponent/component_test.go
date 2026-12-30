package postcomponent

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestInteractiveHTMLBoundaries(t *testing.T) {
	t.Parallel()
	for _, src := range []string{`<script>alert(1)</script>`, `<img src="https://example.com/x">`, `<svg><a href="https://example.com">x</a></svg>`, `<button onclick="x()">Go</button>`, `<meta http-equiv="refresh" content="0;url=https://example.com">`, `<iframe srcdoc="hi"></iframe>`, `<style>@import 'x';</style>`, `<div style="color:red">x</div>`, `<form action="#x"></form>`} {
		t.Run(src, func(t *testing.T) {
			b, _ := json.Marshal(Definition{Version: 1, Title: "Demo", FallbackMarkdown: "Explanation", HTML: src})
			if _, err := Parse(Interactive, string(b)); err == nil {
				t.Fatal("accepted unsafe document markup")
			}
		})
	}
	for _, src := range []string{`<button id="next">Next</button>`, `<svg viewBox="0 0 10 10"><circle cx="5" cy="5" r="2"/></svg>`, `<a href="#step">Step</a>`} {
		b, _ := json.Marshal(Definition{Version: 1, Title: "Demo", FallbackMarkdown: "Explanation", HTML: src})
		if _, err := Parse(Interactive, string(b)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStrictEnvelope(t *testing.T) {
	t.Parallel()
	valid := `{"version":1,"title":"Demo","fallback_markdown":"Description","html":"<p>Hi</p>"}`
	for _, src := range []string{valid + valid, strings.Replace(valid, `"version":1`, `"version":99`, 1), strings.Replace(valid, `"html"`, `"typo"`, 1), `null`, valid[:len(valid)-1] + `,"svg":"<svg/>"}`} {
		if _, err := Parse(Interactive, src); err == nil {
			t.Fatalf("accepted %s", src)
		}
	}
}

func TestChartFence(t *testing.T) {
	t.Parallel()
	if !IsKind(Chart) {
		t.Fatal("arto-chart is not a component kind")
	}
	src := `{"title":" Latency ","data":{"values":[{"q":"p50","ms":12}]},"mark":"bar","encoding":{"x":{"field":"q","type":"ordinal"},"y":{"field":"ms","type":"quantitative"}}}`
	d, err := Parse(Chart, src)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Latency" || d.Chart == nil || d.Chart.Mark != "bar" || d.FallbackMarkdown != "" {
		t.Fatalf("definition = %+v", d)
	}
	// Chart errors keep their field and complete message.
	_, err = Parse(Chart, strings.Replace(src, `"mark":"bar"`, `"mark":"bar","version":1`, 1))
	ve, ok := errors.AsType[*ValidationError](err)
	if !ok || ve.Field != "version" || !strings.Contains(ve.Message, "unsupported key; supported keys are $schema, data") {
		t.Fatalf("err = %#v", err)
	}
	// Other kinds never carry a chart.
	if d, err := Parse(Interactive, `{"version":1,"title":"Demo","fallback_markdown":"Description","html":"<p>Hi</p>"}`); err != nil || d.Chart != nil {
		t.Fatalf("interactive = %+v, %v", d, err)
	}
}
