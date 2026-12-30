// Package svgimage validates a deliberately small, self-contained SVG image
// language and produces animated and animation-free representations.
package svgimage

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	MaxBytes     = 5 << 20
	MaxElements  = 4096
	MaxDepth     = 64
	MaxDimension = 16384
	svgNS        = "http://www.w3.org/2000/svg"
	xlinkNS      = "http://www.w3.org/1999/xlink"
)

// Image contains canonical SVG bytes. Static preserves the author's base
// geometry, so authors must make the unanimated state meaningful.
type Image struct {
	Animated []byte
	Static   []byte
	Width    int
	Height   int
}

type node struct {
	name     string
	attrs    []xml.Attr
	children []*node
	text     string
	refs     []string
}

var elements = map[string]string{
	"svg": "viewBox width height preserveAspectRatio",
	"g":   "", "defs": "", "title": "", "desc": "",
	"rect": "x y width height rx ry", "circle": "cx cy r", "ellipse": "cx cy rx ry",
	"line": "x1 y1 x2 y2", "polyline": "points", "polygon": "points", "path": "d pathLength",
	"text": "x y dx dy textLength lengthAdjust", "tspan": "x y dx dy textLength lengthAdjust",
	"use":            "href x y width height",
	"linearGradient": "x1 y1 x2 y2 gradientUnits gradientTransform spreadMethod href",
	"radialGradient": "cx cy r fx fy fr gradientUnits gradientTransform spreadMethod href",
	"stop":           "offset stop-color stop-opacity",
	"clipPath":       "clipPathUnits", "mask": "x y width height maskUnits maskContentUnits",
	"animate":          "attributeName from to by values dur begin repeatCount repeatDur fill calcMode keyTimes keySplines additive accumulate",
	"animateTransform": "attributeName type from to by values dur begin repeatCount repeatDur fill calcMode keyTimes keySplines additive accumulate",
	"animateMotion":    "path rotate from to by values dur begin repeatCount repeatDur fill calcMode keyTimes keySplines keyPoints additive accumulate",
	"mpath":            "href",
}

const presentation = "id fill stroke color fill-opacity stroke-opacity opacity stroke-width stroke-linecap stroke-linejoin stroke-miterlimit stroke-dasharray stroke-dashoffset fill-rule clip-rule transform clip-path mask font-family font-size font-weight font-style text-anchor dominant-baseline vector-effect"

var (
	idPattern        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)
	numberPattern    = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?(?:px|%)?$`)
	pathPattern      = regexp.MustCompile(`^[MmZzLlHhVvCcSsQqTtAa0-9eE.,+\s-]*$`)
	transformPattern = regexp.MustCompile(`^(?:(?:matrix|translate|scale|rotate|skewX|skewY)\([0-9eE.,+\s-]+\)\s*)+$`)
	colorPattern     = regexp.MustCompile(`^(?:#[0-9a-fA-F]{3,8}|[A-Za-z]+|(?:rgb|rgba|hsl|hsla)\([0-9.,%+\s-]+\))$`)
	fontPattern      = regexp.MustCompile(`^[A-Za-z0-9 ,'-]{1,200}$`)
	clockPattern     = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:ms|s)$`)
	mediaPathPattern = regexp.MustCompile(`^/media/[0-9a-f]{24}\.svg$`)
)

// StaticURL returns the reduced-motion variant of a canonical uploaded SVG
// path. External URLs and paths with a query are not rewritten.
func StaticURL(raw string) string {
	if !mediaPathPattern.MatchString(raw) {
		return ""
	}
	return raw + "?motion=reduce"
}

func animation(name string) bool {
	return name == "animate" || name == "animateTransform" || name == "animateMotion"
}

func includes(list, item string) bool { return slices.Contains(strings.Fields(list), item) }

// Parse rejects unsupported markup rather than silently changing its meaning.
// No browser or script engine is involved. CSS and external resources are not
// part of this language; animation is limited to declarative SMIL geometry/paint.
func Parse(src []byte) (Image, error) {
	return parse(src, false)
}

// ParseWithoutMetadata validates SVG and omits non-rendered titles,
// and descriptions from its canonical variants.
func ParseWithoutMetadata(src []byte) (Image, error) {
	return parse(src, true)
}

func isMetadata(name string) bool {
	return name == "title" || name == "desc"
}

func parse(src []byte, stripMetadata bool) (Image, error) {
	if len(src) == 0 || len(src) > MaxBytes {
		return Image{}, fmt.Errorf("SVG must contain 1–%d bytes", MaxBytes)
	}
	d := xml.NewDecoder(bytes.NewReader(src))
	var root *node
	var stack []*node
	ids := map[string]*node{}
	count := 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Image{}, fmt.Errorf("invalid SVG XML: %w", err)
		}
		switch t := t.(type) {
		case xml.StartElement:
			count++
			if count > MaxElements || len(stack) >= MaxDepth {
				return Image{}, fmt.Errorf("SVG exceeds %d elements or %d levels", MaxElements, MaxDepth)
			}
			if t.Name.Space != "" && t.Name.Space != svgNS {
				return Image{}, fmt.Errorf("unsupported SVG namespace")
			}
			if _, ok := elements[t.Name.Local]; !ok {
				return Image{}, fmt.Errorf("unsupported SVG element %q", t.Name.Local)
			}
			n := &node{name: t.Name.Local}
			if len(stack) == 0 {
				if root != nil || n.name != "svg" {
					return Image{}, fmt.Errorf("SVG requires exactly one svg root")
				}
				root = n
			} else {
				parent := stack[len(stack)-1]
				if n.name == "svg" || isMetadata(parent.name) || animation(parent.name) && !(parent.name == "animateMotion" && n.name == "mpath") {
					return Image{}, fmt.Errorf("unsupported SVG nesting")
				}
				if n.name == "mpath" && parent.name != "animateMotion" {
					return Image{}, fmt.Errorf("mpath requires animateMotion")
				}
				parent.children = append(parent.children, n)
			}
			seen := map[string]bool{}
			for _, a := range t.Attr {
				if a.Name.Local == "xmlns" && a.Name.Space == "" || a.Name.Space == "xmlns" {
					if a.Value != svgNS && a.Value != xlinkNS {
						return Image{}, fmt.Errorf("unsupported SVG namespace declaration")
					}
					continue
				}
				if a.Name.Space != "" && !(a.Name.Space == xlinkNS && a.Name.Local == "href") {
					return Image{}, fmt.Errorf("unsupported namespaced SVG attribute")
				}
				a.Name.Space = ""
				if seen[a.Name.Local] {
					return Image{}, fmt.Errorf("duplicate SVG attribute %q", a.Name.Local)
				}
				seen[a.Name.Local] = true
				if !includes(elements[n.name], a.Name.Local) && !includes(presentation, a.Name.Local) {
					return Image{}, fmt.Errorf("unsupported SVG attribute %q", a.Name.Local)
				}
				if err := validateAttr(n, a.Name.Local, a.Value); err != nil {
					return Image{}, err
				}
				n.attrs = append(n.attrs, a)
				if a.Name.Local == "id" {
					if animation(n.name) || n.name == "mpath" {
						return Image{}, fmt.Errorf("SVG animation nodes cannot have ids")
					}
					if ids[a.Value] != nil {
						return Image{}, fmt.Errorf("duplicate SVG id %q", a.Value)
					}
					ids[a.Value] = n
				}
			}
			if animation(n.name) {
				if err := validateAnimation(n); err != nil {
					return Image{}, err
				}
			}
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 {
				if strings.TrimSpace(string(t)) != "" {
					return Image{}, fmt.Errorf("text outside SVG")
				}
				continue
			}
			if strings.TrimSpace(string(t)) != "" || includes("text tspan title desc", stack[len(stack)-1].name) {
				stack[len(stack)-1].children = append(stack[len(stack)-1].children, &node{text: string(t)})
			}
		case xml.ProcInst:
			if t.Target != "xml" || root != nil {
				return Image{}, fmt.Errorf("SVG processing instructions are not supported")
			}
		case xml.Directive:
			return Image{}, fmt.Errorf("SVG declarations and external entities are not supported")
		}
	}
	if root == nil {
		return Image{}, fmt.Errorf("SVG root required")
	}
	w, h, err := dimensions(root)
	if err != nil {
		return Image{}, err
	}
	if stripMetadata {
		for id, n := range ids {
			if isMetadata(n.name) {
				delete(ids, id)
			}
		}
	}
	if _, err := complexity(root, ids, map[*node]bool{}, map[*node]int{}); err != nil {
		return Image{}, err
	}
	animated, err := serialize(root, false, false)
	if err != nil {
		return Image{}, err
	}
	if len(animated) > MaxBytes {
		return Image{}, fmt.Errorf("normalized SVG exceeds %d bytes", MaxBytes)
	}
	if stripMetadata {
		animated, err = serialize(root, false, true)
		if err != nil {
			return Image{}, err
		}
	}
	static, err := serialize(root, true, stripMetadata)
	if err != nil {
		return Image{}, err
	}
	return Image{Animated: animated, Static: static, Width: w, Height: h}, nil
}

func attr(n *node, key string) string {
	for _, a := range n.attrs {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}

func reference(n *node, value string) error {
	if !strings.HasPrefix(value, "#") || !idPattern.MatchString(value[1:]) {
		return fmt.Errorf("SVG references must be local #ids")
	}
	n.refs = append(n.refs, value[1:])
	return nil
}

func numericList(s string) bool {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		if !numberPattern.MatchString(p) {
			return false
		}
		v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSuffix(p, "px"), "%"), 64)
		if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
			return false
		}
	}
	return true
}

func paint(n *node, value string) error {
	if strings.HasPrefix(value, "url(") && strings.HasSuffix(value, ")") {
		return reference(n, value[4:len(value)-1])
	}
	if !colorPattern.MatchString(value) {
		return fmt.Errorf("unsupported SVG paint %q", value)
	}
	return nil
}

func validateAttr(n *node, key, value string) error {
	bad := func() error { return fmt.Errorf("invalid SVG %s value %q", key, value) }
	switch key {
	case "id":
		if !idPattern.MatchString(value) {
			return bad()
		}
	case "href":
		return reference(n, value)
	case "fill", "stroke", "color", "stop-color":
		if animation(n.name) && key == "fill" {
			if !includes("freeze remove", value) {
				return bad()
			}
		} else {
			return paint(n, value)
		}
	case "clip-path", "mask":
		if value != "none" {
			if !strings.HasPrefix(value, "url(") || !strings.HasSuffix(value, ")") {
				return bad()
			}
			return reference(n, value[4:len(value)-1])
		}
	case "d", "path":
		if !pathPattern.MatchString(value) {
			return bad()
		}
	case "transform", "gradientTransform":
		if !transformPattern.MatchString(value) {
			return bad()
		}
	case "font-family":
		if !fontPattern.MatchString(value) {
			return bad()
		}
	case "attributeName":
		if !includes("x y x1 y1 x2 y2 cx cy r rx ry width height dx dy opacity fill-opacity stroke-opacity stroke-width stroke-dashoffset fill stroke color stop-color stop-opacity d points transform", value) {
			return bad()
		}
	case "type":
		if !includes("translate scale rotate skewX skewY", value) {
			return bad()
		}
	case "dur", "begin", "repeatDur":
		if !clockPattern.MatchString(value) {
			return bad()
		}
		seconds, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSuffix(value, "ms"), "s"), 64)
		if err != nil || math.IsInf(seconds, 0) || key != "begin" && seconds <= 0 {
			return bad()
		}
	case "repeatCount":
		if value != "indefinite" {
			count, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsInf(count, 0) || math.IsNaN(count) || count <= 0 {
				return bad()
			}
		}
	case "from", "to", "by", "values": // Target-dependent validation runs after all attributes.
	case "keyTimes", "keySplines", "keyPoints":
		for _, part := range strings.Split(value, ";") {
			if !numericList(part) {
				return bad()
			}
		}
	case "rotate":
		if !includes("auto auto-reverse", value) && !numberPattern.MatchString(value) {
			return bad()
		}
	case "calcMode":
		if !includes("discrete linear paced spline", value) {
			return bad()
		}
	case "additive":
		if !includes("replace sum", value) {
			return bad()
		}
	case "accumulate":
		if !includes("none sum", value) {
			return bad()
		}
	case "gradientUnits", "clipPathUnits", "maskUnits", "maskContentUnits":
		if !includes("userSpaceOnUse objectBoundingBox", value) {
			return bad()
		}
	case "spreadMethod":
		if !includes("pad reflect repeat", value) {
			return bad()
		}
	case "fill-rule", "clip-rule":
		if !includes("nonzero evenodd", value) {
			return bad()
		}
	case "stroke-linecap":
		if !includes("butt round square", value) {
			return bad()
		}
	case "stroke-linejoin":
		if !includes("miter round bevel", value) {
			return bad()
		}
	case "font-style":
		if !includes("normal italic oblique", value) {
			return bad()
		}
	case "font-weight":
		if !includes("normal bold bolder lighter", value) && !numberPattern.MatchString(value) {
			return bad()
		}
	case "text-anchor":
		if !includes("start middle end", value) {
			return bad()
		}
	case "dominant-baseline":
		if !includes("auto middle central hanging alphabetic ideographic text-after-edge text-before-edge", value) {
			return bad()
		}
	case "vector-effect":
		if !includes("none non-scaling-stroke", value) {
			return bad()
		}
	case "lengthAdjust":
		if !includes("spacing spacingAndGlyphs", value) {
			return bad()
		}
	case "preserveAspectRatio":
		parts := strings.Fields(value)
		if len(parts) < 1 || len(parts) > 2 || !includes("none xMinYMin xMidYMin xMaxYMin xMinYMid xMidYMid xMaxYMid xMinYMax xMidYMax xMaxYMax", parts[0]) || len(parts) == 2 && !includes("meet slice", parts[1]) {
			return bad()
		}
	case "stroke-dasharray":
		if value != "none" && !numericList(value) {
			return bad()
		}
	default:
		if !numericList(value) {
			return bad()
		}
	}
	return nil
}

func validateAnimation(n *node) error {
	target := attr(n, "attributeName")
	if n.name == "animateTransform" {
		if target != "transform" || attr(n, "type") == "" {
			return fmt.Errorf("animateTransform requires attributeName transform and type")
		}
	} else if n.name == "animate" && (target == "" || target == "transform") {
		return fmt.Errorf("animate requires a supported geometry or paint attributeName")
	}
	if attr(n, "dur") == "" {
		return fmt.Errorf("SVG animation requires a finite dur")
	}
	for _, key := range []string{"from", "to", "by", "values"} {
		value := attr(n, key)
		if value == "" {
			continue
		}
		for _, part := range strings.Split(value, ";") {
			part = strings.TrimSpace(part)
			if n.name != "animate" {
				if !numericList(part) {
					return fmt.Errorf("invalid SVG animation %s", key)
				}
			} else if includes("fill stroke color stop-color", target) {
				// Animated paint cannot introduce URL references, even internal ones.
				if !colorPattern.MatchString(part) {
					return fmt.Errorf("SVG animation paint must be a color")
				}
			} else if target == "d" {
				if !pathPattern.MatchString(part) {
					return fmt.Errorf("invalid animated SVG path")
				}
			} else if !numericList(part) {
				return fmt.Errorf("invalid SVG animation %s", key)
			}
		}
	}
	return nil
}

func dimensions(n *node) (int, int, error) {
	var vw, vh float64
	if vb := attr(n, "viewBox"); vb != "" {
		parts := strings.Fields(strings.ReplaceAll(vb, ",", " "))
		if len(parts) != 4 {
			return 0, 0, fmt.Errorf("SVG viewBox requires four numbers")
		}
		for i, p := range parts {
			v, err := strconv.ParseFloat(p, 64)
			if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
				return 0, 0, fmt.Errorf("invalid SVG viewBox")
			}
			if i == 2 {
				vw = v
			}
			if i == 3 {
				vh = v
			}
		}
		if vw <= 0 || vh <= 0 {
			return 0, 0, fmt.Errorf("SVG viewBox size must be positive")
		}
	}
	parse := func(s string, fallback float64) (int, error) {
		v := fallback
		if s != "" {
			var err error
			v, err = strconv.ParseFloat(strings.TrimSuffix(s, "px"), 64)
			if err != nil {
				return 0, fmt.Errorf("SVG width and height must be positive numbers or px")
			}
		}
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > MaxDimension {
			return 0, fmt.Errorf("SVG dimensions must be 1–%d px per side", MaxDimension)
		}
		return int(math.Ceil(v)), nil
	}
	w, err := parse(attr(n, "width"), vw)
	if err != nil {
		return 0, 0, err
	}
	h, err := parse(attr(n, "height"), vh)
	if err != nil {
		return 0, 0, err
	}
	return w, h, nil
}

func complexity(n *node, ids map[string]*node, visiting map[*node]bool, memo map[*node]int) (int, error) {
	if visiting[n] {
		return 0, fmt.Errorf("cyclic SVG references are not supported")
	}
	if cost, ok := memo[n]; ok {
		return cost, nil
	}
	visiting[n] = true
	cost := 1
	children := slices.Clone(n.children)
	for _, ref := range n.refs {
		target := ids[ref]
		if target == nil {
			return 0, fmt.Errorf("unknown SVG reference #%s", ref)
		}
		children = append(children, target)
	}
	for _, child := range children {
		c, err := complexity(child, ids, visiting, memo)
		if err != nil {
			return 0, err
		}
		cost += c
		if cost > MaxElements*4 {
			return 0, fmt.Errorf("SVG references expand beyond %d elements", MaxElements*4)
		}
	}
	visiting[n] = false
	memo[n] = cost
	return cost, nil
}

func serialize(root *node, static, stripMetadata bool) ([]byte, error) {
	var b bytes.Buffer
	e := xml.NewEncoder(&b)
	var write func(*node) error
	write = func(n *node) error {
		if static && animation(n.name) || stripMetadata && isMetadata(n.name) {
			return nil
		}
		if n.name == "" {
			return e.EncodeToken(xml.CharData(n.text))
		}
		attrs := slices.Clone(n.attrs)
		if n == root {
			attrs = append([]xml.Attr{{Name: xml.Name{Local: "xmlns"}, Value: svgNS}}, attrs...)
		}
		start := xml.StartElement{Name: xml.Name{Local: n.name}, Attr: attrs}
		if err := e.EncodeToken(start); err != nil {
			return err
		}
		for _, child := range n.children {
			if err := write(child); err != nil {
				return err
			}
		}
		return e.EncodeToken(start.End())
	}
	if err := write(root); err != nil {
		return nil, err
	}
	if err := e.Flush(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
