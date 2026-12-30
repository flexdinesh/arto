package svgimage_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/svgimage"
)

const animated = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 60"><title>Moving dot</title><circle cx="20" cy="30" r="8" fill="#abc"><animate attributeName="cx" values="20;100;20" dur="2s" repeatCount="indefinite"/></circle></svg>`

func TestAnimationAndStaticBaseline(t *testing.T) {
	t.Parallel()
	got, err := svgimage.Parse([]byte(animated))
	if err != nil {
		t.Fatal(err)
	}
	if got.Width != 120 || got.Height != 60 {
		t.Fatalf("dimensions = %dx%d", got.Width, got.Height)
	}
	if !bytes.Contains(got.Animated, []byte(`<animate `)) || bytes.Contains(got.Static, []byte(`<animate`)) {
		t.Fatalf("animation variants = %s / %s", got.Animated, got.Static)
	}
	if !bytes.Contains(got.Static, []byte(`cx="20"`)) || !bytes.Contains(got.Static, []byte("Moving dot")) {
		t.Fatalf("static baseline missing: %s", got.Static)
	}
	again, err := svgimage.Parse(got.Animated)
	if err != nil || !bytes.Equal(again.Animated, got.Animated) || !bytes.Equal(again.Static, got.Static) {
		t.Fatalf("canonical reparsing changed output: %v", err)
	}
}

func TestSelfContainedVocabulary(t *testing.T) {
	t.Parallel()
	src := `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="120px" height="60" viewBox="0 0 120 60"><defs><linearGradient id="paint"><stop offset="0%" stop-color="red"/><stop offset="100%" stop-color="blue"/></linearGradient><path id="track" d="M 10 10 L 110 50"/><clipPath id="clip"><rect width="120" height="60"/></clipPath></defs><g clip-path="url(#clip)"><rect width="120" height="60" fill="url(#paint)"/><use xlink:href="#track" stroke="currentColor"/><text x="5" y="20" font-family="sans-serif">A &amp; B<tspan dx="2">label</tspan></text><circle r="2"><animateMotion dur="3s" repeatCount="indefinite"><mpath href="#track"/></animateMotion></circle><g><animateTransform attributeName="transform" type="rotate" from="0 60 30" to="360 60 30" dur="2s" repeatCount="indefinite"/><rect width="10" height="10"/></g></g></svg>`
	got, err := svgimage.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(got.Animated, []byte(`href="#track"`)) || !bytes.Contains(got.Animated, []byte(`A &amp; B`)) {
		t.Fatalf("canonical image lost content: %s", got.Animated)
	}
	if bytes.Contains(got.Static, []byte(`mpath`)) || bytes.Contains(got.Static, []byte(`animateTransform`)) {
		t.Fatalf("static still animates: %s", got.Static)
	}
	if _, err := svgimage.Parse(got.Static); err != nil {
		t.Fatalf("static not valid: %v", err)
	}
}

func TestRejectsActiveOrExternalContent(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"script":              `<script>alert(1)</script>`,
		"event":               `<circle onload="alert(1)"/>`,
		"style element":       `<style>circle {fill:red}</style>`,
		"style attribute":     `<circle style="fill:red"/>`,
		"embedded html":       `<foreignObject><div xmlns="http://www.w3.org/1999/xhtml">x</div></foreignObject>`,
		"image":               `<image href="https://example.com/x.png"/>`,
		"external use":        `<use href="https://example.com/x.svg#foo"/>`,
		"script use":          `<use href="javascript:alert(1)"/>`,
		"encoded script use":  `<use href="java&#x73;cript:alert(1)"/>`,
		"external gradient":   `<linearGradient href="//example.com/x.svg#g"/>`,
		"external paint":      `<circle fill="url(https://example.com/x.svg#p)"/>`,
		"encoded paint":       `<circle fill="url(&#x68;ttps://example.com/x.svg#p)"/>`,
		"unknown reference":   `<use href="#missing"/>`,
		"cycle":               `<g id="x"><use href="#x"/></g>`,
		"namespace":           `<circle xmlns="https://example.com"/>`,
		"duplicate id":        `<g id="x"/><g id="x"/>`,
		"duplicate href":      `<defs><path id="p"/></defs><use xmlns:xlink="http://www.w3.org/1999/xlink" href="#p" xlink:href="#p"/>`,
		"animate URL":         `<use><animate attributeName="href" to="https://example.com/x" dur="1s"/></use>`,
		"animate event":       `<circle><animate attributeName="onload" to="alert(1)" dur="1s"/></circle>`,
		"animate CSS":         `<circle><animate attributeName="style" to="background:url(https://example.com)" dur="1s"/></circle>`,
		"animate paint URL":   `<circle><animate attributeName="fill" values="red;url(https://example.com/x)" dur="1s"/></circle>`,
		"animate link target": `<circle><animate attributeName="cx" href="https://example.com" to="5" dur="1s"/></circle>`,
		"set":                 `<set attributeName="href" to="javascript:alert(1)"/>`,
		"metadata":            `<metadata><script>alert(1)</script></metadata>`,
		"link":                `<a href="https://example.com"><text>x</text></a>`,
		"instruction":         `<?xml-stylesheet href="https://example.com"?>`,
		"entity":              `&unknown;`,
		"event timing":        `<circle><animate attributeName="cx" to="5" dur="1s" begin="click"/></circle>`,
		"zero duration":       `<circle><animate attributeName="cx" to="5" dur="0.0s"/></circle>`,
		"infinite numeric":    `<circle cx="1e999"/>`,
		"invalid repeat":      `<circle><animate attributeName="cx" to="5" dur="1s" repeatCount="NaN"/></circle>`,
		"animation reference": `<circle><animate id="a" attributeName="cx" to="5" dur="1s"/></circle><use href="#a"/>`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := svgimage.Parse([]byte(`<svg viewBox="0 0 100 100">` + body + `</svg>`)); err == nil {
				t.Fatal("unsafe SVG accepted")
			}
		})
	}
	for _, src := range []string{`<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg viewBox="0 0 1 1">&x;</svg>`, `<svg width="1" height="1"/><svg width="1" height="1"/>`, `<svg viewBox="0 0 100 100">`} {
		if _, err := svgimage.Parse([]byte(src)); err == nil {
			t.Fatalf("accepted %s", src)
		}
	}
}

func TestDimensionsAndComplexityBounds(t *testing.T) {
	t.Parallel()
	for _, attrs := range []string{``, `viewBox="0 0 0 2"`, `width="-1" height="1"`, `width="100%" height="10"`, `width="16385" height="1"`, `viewBox="0 0 1e999 5"`, `viewBox="0 0 5"`} {
		if _, err := svgimage.Parse([]byte(`<svg ` + attrs + `/>`)); err == nil {
			t.Errorf("accepted dimensions %s", attrs)
		}
	}
	for name, body := range map[string]string{
		"deep": strings.Repeat(`<g>`, svgimage.MaxDepth) + strings.Repeat(`</g>`, svgimage.MaxDepth),
		"wide": strings.Repeat(`<circle/>`, svgimage.MaxElements),
	} {
		if _, err := svgimage.Parse([]byte(`<svg width="1" height="1">` + body + `</svg>`)); err == nil {
			t.Errorf("accepted %s SVG", name)
		}
	}
	if _, err := svgimage.Parse(bytes.Repeat([]byte(" "), svgimage.MaxBytes+1)); err == nil {
		t.Error("accepted oversized SVG")
	}
}

func TestStaticURL(t *testing.T) {
	t.Parallel()
	path := "/media/0123456789abcdef01234567.svg"
	if got := svgimage.StaticURL(path); got != path+"?motion=reduce" {
		t.Fatalf("StaticURL = %q", got)
	}
	for _, path := range []string{"https://example.com/media/0123456789abcdef01234567.svg", "/media/0123456789abcdef01234567.png", "/media/0123456789abcdef01234567.svg?x=1", "/media/ABCDEF0123456789abcdef01.svg", "/media/../foo.svg"} {
		if got := svgimage.StaticURL(path); got != "" {
			t.Errorf("StaticURL(%q) = %q", path, got)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(animated))
	f.Add([]byte(`<svg viewBox="0 0 5 5"><use href="#x"/></svg>`))
	f.Fuzz(func(t *testing.T, src []byte) {
		got, err := svgimage.Parse(src)
		if err != nil {
			return
		}
		again, err := svgimage.Parse(got.Animated)
		if err != nil || !bytes.Equal(got.Animated, again.Animated) {
			t.Fatalf("unstable canonical SVG: %v", err)
		}
		if _, err := svgimage.Parse(got.Static); err != nil {
			t.Fatalf("invalid static SVG: %v", err)
		}
	})
}
