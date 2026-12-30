package chart

import (
	"cmp"
	"fmt"
	"html"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Options configures Render.
type Options struct {
	// IDPrefix namespaces the SVG's title and desc ids within the page.
	IDPrefix string
}

const (
	viewW, viewH = 640.0, 360.0
	fontSize     = 12.0
	charWidth    = 0.6 * fontSize // estimated advance of the mono tick face
	tickGap      = 6.0
	labelGap     = 8.0 // minimum space between x tick labels
	inset        = 8.0 // continuous x keeps end points off the plot edge
	maxTickRunes = 24
	maxRotRunes  = 16
	barShare     = 0.7 // share of a band a bar fills
	pointRadius  = 3.5
	yTickCount   = 5
	xTickCount   = 6
	sin45        = 0.7071
)

var markNames = map[string]string{markBar: "Bar chart", markLine: "Line chart", markArea: "Area chart", markPoint: "Scatter plot"}

type tick struct {
	pos    float64
	label  string
	anchor string // text-anchor of a horizontal label
}

// plot holds the scales and layout of one rendering.
type plot struct {
	s           Spec
	categorical bool
	pos         []float64 // per row: category index or continuous x
	xs          []float64 // distinct x positions, ascending
	grid        [][]int   // [x][series] → row index, -1 when absent
	stacked     bool
	lo, hi      [][]float64 // stacked: [x][series] band
	xMin, xMax  float64     // continuous x domain
	xTicks      []tick
	yTicks      []float64
	yDecimals   int
	x0, x1      float64 // plot area
	y0, y1      float64 // y0 is the top
	step        float64 // categorical band width
	rotate      bool
	every       int // categorical: label every nth band
}

// Render draws a validated spec as an SVG with a responsive viewBox. Series
// carry the classes post-chart__s1…s6; every colour comes from CSS.
func Render(s Spec, o Options) string {
	id := o.IDPrefix
	if id == "" {
		id = "chart"
	}
	p := newPlot(s)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" class="post-chart__svg" viewBox="0 0 %s %s" font-size="%s" role="img" aria-labelledby="%s-title" aria-describedby="%s-desc">`,
		num(viewW), num(viewH), num(fontSize), esc(id), esc(id))
	fmt.Fprintf(&b, `<title id="%s-title">%s</title><desc id="%s-desc">%s</desc>`, esc(id), esc(s.Title), esc(id), esc(summary(s)))

	b.WriteString(`<g class="post-chart__grid">`)
	for _, v := range p.yTicks {
		y := p.yPx(v)
		fmt.Fprintf(&b, `<line x1="%s" y1="%s" x2="%s" y2="%s"/>`, num(p.x0), num(y), num(p.x1), num(y))
	}
	b.WriteString(`</g>`)
	p.marks(&b)
	zero := p.yPx(0)
	fmt.Fprintf(&b, `<line class="post-chart__axis" x1="%s" y1="%s" x2="%s" y2="%s"/>`, num(p.x0), num(zero), num(p.x1), num(zero))

	b.WriteString(`<g class="post-chart__tick">`)
	for _, v := range p.yTicks {
		fmt.Fprintf(&b, `<text x="%s" y="%s" dy="0.32em" text-anchor="end">%s</text>`, num(p.x0-tickGap), num(p.yPx(v)), esc(formatNumber(v, p.yDecimals)))
	}
	ty := p.y1 + tickGap
	for _, t := range p.xTicks {
		x := p.xPx(t.pos)
		if p.rotate {
			fmt.Fprintf(&b, `<text x="%s" y="%s" dy="0.35em" text-anchor="end" transform="rotate(-45 %s %s)">%s</text>`, num(x), num(ty), num(x), num(ty), esc(t.label))
		} else {
			fmt.Fprintf(&b, `<text x="%s" y="%s" dy="0.71em" text-anchor="%s">%s</text>`, num(x), num(ty), cmp.Or(t.anchor, "middle"), esc(t.label))
		}
	}
	b.WriteString(`</g>`)

	b.WriteString(`<g class="post-chart__axis-title">`)
	xTitle := truncate(s.X.Label(), int((p.x1-p.x0)/charWidth))
	fmt.Fprintf(&b, `<text x="%s" y="%s" text-anchor="middle">%s</text>`, num((p.x0+p.x1)/2), num(viewH-6), esc(xTitle))
	yTitle := truncate(s.Y.Label(), int((p.y1-p.y0)/charWidth))
	fmt.Fprintf(&b, `<text transform="translate(%s %s) rotate(-90)" text-anchor="middle">%s</text>`, num(4+fontSize), num((p.y0+p.y1)/2), esc(yTitle))
	b.WriteString(`</g></svg>`)
	return b.String()
}

// summary describes the chart for assistive technology.
func summary(s Spec) string {
	out := fmt.Sprintf("%s of %s by %s", markNames[s.Mark], s.Y.Label(), s.X.Label())
	if s.Color.Field != "" {
		if s.Mark == markBar || s.Mark == markArea {
			out += ", stacked by " + s.Color.Label()
		} else {
			out += ", one series per " + s.Color.Label()
		}
	}
	out += "."
	if s.Description != "" {
		out += " " + s.Description
	}
	return out
}

func newPlot(s Spec) *plot {
	p := &plot{s: s}
	p.categorical = s.X.Type == typeNominal || s.X.Type == typeOrdinal || (s.X.Type == typeTemporal && s.Mark == markBar)
	p.stacked = s.Color.Field != "" && (s.Mark == markBar || s.Mark == markArea)

	// x positions: categories keep data order (temporal ones sort by time);
	// continuous x is the value itself.
	order := make([]int, len(s.rows))
	for i := range order {
		order[i] = i
	}
	if s.X.Type == typeTemporal || s.X.Type == typeQuantitative {
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(s.rows[a].xNum, s.rows[b].xNum) })
	}
	p.pos = make([]float64, len(s.rows))
	xIndex := map[string]int{}
	var labels []string
	for _, ri := range order {
		r := s.rows[ri]
		xi, ok := xIndex[r.xKey]
		if !ok {
			xi = len(labels)
			xIndex[r.xKey] = xi
			labels = append(labels, r.x)
			if p.categorical {
				p.xs = append(p.xs, float64(xi))
			} else {
				p.xs = append(p.xs, r.xNum)
			}
		}
		p.pos[ri] = p.xs[xi]
	}
	nSeries := max(1, len(s.series))
	p.grid = make([][]int, len(p.xs))
	for xi := range p.grid {
		p.grid[xi] = slices.Repeat([]int{-1}, nSeries)
	}
	for ri, r := range s.rows {
		p.grid[xIndex[r.xKey]][r.series] = ri
	}

	// y domain: zero, every value, and every stacked band edge.
	yMin, yMax := 0.0, 0.0
	if p.stacked {
		p.lo, p.hi = make([][]float64, len(p.xs)), make([][]float64, len(p.xs))
		for xi := range p.xs {
			p.lo[xi], p.hi[xi] = make([]float64, nSeries), make([]float64, nSeries)
			up, down := 0.0, 0.0
			for si := range nSeries {
				ri := p.grid[xi][si]
				switch {
				case ri < 0 || !s.rows[ri].hasY:
					p.lo[xi][si], p.hi[xi][si] = up, up
				case s.rows[ri].y >= 0:
					p.lo[xi][si], p.hi[xi][si] = up, up+s.rows[ri].y
					up += s.rows[ri].y
				default:
					p.lo[xi][si], p.hi[xi][si] = down+s.rows[ri].y, down
					down += s.rows[ri].y
				}
			}
			yMin, yMax = min(yMin, down), max(yMax, up)
		}
	} else {
		for _, r := range s.rows {
			if r.hasY {
				yMin, yMax = min(yMin, r.y), max(yMax, r.y)
			}
		}
	}
	if yMin == yMax {
		yMax = 1
	}
	p.yTicks, p.yDecimals = niceTicks(yMin, yMax, yTickCount)

	// x ticks and the continuous domain.
	switch {
	case p.categorical:
		for xi, l := range labels {
			p.xTicks = append(p.xTicks, tick{pos: float64(xi), label: truncate(l, maxTickRunes)})
		}
	case s.X.Type == typeQuantitative:
		ticks, decimals := niceTicks(p.xs[0], p.xs[len(p.xs)-1], xTickCount)
		for _, v := range ticks {
			p.xTicks = append(p.xTicks, tick{pos: v, label: formatNumber(v, decimals)})
		}
		p.xMin, p.xMax = ticks[0], ticks[len(ticks)-1]
	default:
		for xi, l := range labels {
			p.xTicks = append(p.xTicks, tick{pos: p.xs[xi], label: truncate(l, maxTickRunes)})
		}
		p.xMin, p.xMax = p.xs[0], p.xs[len(p.xs)-1]
	}
	p.layout()
	return p
}

// layout sizes the margins around the plot from estimated label widths and
// keeps x labels legible: horizontal when they fit, else rotated and thinned.
func (p *plot) layout() {
	yLabelW := 0.0
	for _, v := range p.yTicks {
		yLabelW = max(yLabelW, textWidth(formatNumber(v, p.yDecimals)))
	}
	left := 4 + fontSize + labelGap + yLabelW + tickGap
	right := 12.0
	p.y0 = 10
	labelH := fontSize
	p.every = 1
	if p.categorical {
		n := float64(len(p.xTicks))
		maxW := 0.0
		for _, t := range p.xTicks {
			maxW = max(maxW, textWidth(t.label))
		}
		p.step = (viewW - left - right) / n
		if maxW+labelGap > p.step {
			p.rotate = true
			maxW = 0
			for i := range p.xTicks {
				p.xTicks[i].label = truncate(p.xTicks[i].label, maxRotRunes)
				maxW = max(maxW, textWidth(p.xTicks[i].label))
			}
			// The first label slants left from its band centre.
			left = max(left, maxW*sin45+4-p.step/2)
			p.step = (viewW - left - right) / n
			p.every = int(math.Ceil(fontSize * 1.5 / p.step))
			labelH = (maxW + fontSize) * sin45
		}
		if p.every > 1 {
			var kept []tick
			for i, t := range p.xTicks {
				if i%p.every == 0 {
					kept = append(kept, t)
				}
			}
			p.xTicks = kept
		}
	}
	p.x0, p.x1 = left, viewW-right
	p.y1 = viewH - (tickGap + labelH + 10 + fontSize + 6)
	if !p.categorical {
		// A label that would cross the plot edge is flushed inward; then
		// greedy thinning keeps a label only when it clears the last one.
		var kept []tick
		lastRight := math.Inf(-1)
		for _, t := range p.xTicks {
			x, w := p.xPx(t.pos), textWidth(t.label)
			from := x - w/2
			switch {
			case from < p.x0:
				t.anchor, from = "start", x
			case x+w/2 > p.x1:
				t.anchor, from = "end", x-w
			}
			if from >= lastRight+labelGap {
				kept = append(kept, t)
				lastRight = from + w
			}
		}
		p.xTicks = kept
	}
}

func (p *plot) xPx(pos float64) float64 {
	if p.categorical {
		return p.x0 + (pos+0.5)*p.step
	}
	if p.xMax == p.xMin {
		return (p.x0 + p.x1) / 2
	}
	return p.x0 + inset + (pos-p.xMin)/(p.xMax-p.xMin)*(p.x1-p.x0-2*inset)
}

func (p *plot) yPx(v float64) float64 {
	t0, tn := p.yTicks[0], p.yTicks[len(p.yTicks)-1]
	return p.y1 - (v-t0)/(tn-t0)*(p.y1-p.y0)
}

// marks draws one group per series; CSS colours it by its class.
func (p *plot) marks(b *strings.Builder) {
	s := p.s
	for si := range max(1, len(s.series)) {
		fmt.Fprintf(b, `<g class="post-chart__s%d">`, si+1)
		switch s.Mark {
		case markBar:
			p.bars(b, si)
		case markArea:
			if p.stacked {
				p.stackedArea(b, si)
			} else {
				p.lines(b, si, true)
			}
		case markLine:
			p.lines(b, si, false)
		case markPoint:
			for ri, r := range s.rows {
				if r.series == si && r.hasY {
					p.point(b, p.pos[ri], r.y)
				}
			}
		}
		b.WriteString(`</g>`)
	}
}

func (p *plot) bars(b *strings.Builder, si int) {
	w := max(1, p.step*barShare)
	for xi := range p.xs {
		ri := p.grid[xi][si]
		if ri < 0 || !p.s.rows[ri].hasY {
			continue
		}
		lo, hi := min(0, p.s.rows[ri].y), max(0, p.s.rows[ri].y)
		if p.stacked {
			lo, hi = p.lo[xi][si], p.hi[xi][si]
		}
		top := p.yPx(hi)
		fmt.Fprintf(b, `<rect class="post-chart__bar" x="%s" y="%s" width="%s" height="%s"/>`,
			num(p.xPx(p.xs[xi])-w/2), num(top), num(w), num(p.yPx(lo)-top))
	}
}

func (p *plot) stackedArea(b *strings.Builder, si int) {
	if len(p.xs) == 1 {
		p.point(b, p.xs[0], p.hi[0][si])
		return
	}
	var d strings.Builder
	for xi, x := range p.xs {
		d.WriteString(pathStep(xi == 0, p.xPx(x), p.yPx(p.hi[xi][si])))
	}
	for xi := len(p.xs) - 1; xi >= 0; xi-- {
		d.WriteString(pathStep(false, p.xPx(p.xs[xi]), p.yPx(p.lo[xi][si])))
	}
	fmt.Fprintf(b, `<path class="post-chart__area" d="%sZ"/>`, d.String())
}

// lines draws a series in x order, breaking at null values. An area closes
// each run down to zero; a run of one value is drawn as a point.
func (p *plot) lines(b *strings.Builder, si int, area bool) {
	var run [][2]float64
	flush := func() {
		switch {
		case len(run) == 1:
			p.point(b, run[0][0], run[0][1])
		case len(run) > 1:
			var d strings.Builder
			for i, pt := range run {
				d.WriteString(pathStep(i == 0, p.xPx(pt[0]), p.yPx(pt[1])))
			}
			if area {
				d.WriteString(pathStep(false, p.xPx(run[len(run)-1][0]), p.yPx(0)))
				d.WriteString(pathStep(false, p.xPx(run[0][0]), p.yPx(0)))
				fmt.Fprintf(b, `<path class="post-chart__area" d="%sZ"/>`, d.String())
			} else {
				fmt.Fprintf(b, `<path class="post-chart__line" d="%s"/>`, d.String())
			}
		}
		run = run[:0]
	}
	for xi, x := range p.xs {
		ri := p.grid[xi][si]
		switch {
		case ri < 0:
		case !p.s.rows[ri].hasY:
			flush()
		default:
			run = append(run, [2]float64{x, p.s.rows[ri].y})
		}
	}
	flush()
}

func (p *plot) point(b *strings.Builder, pos, y float64) {
	fmt.Fprintf(b, `<circle class="post-chart__point" cx="%s" cy="%s" r="%s"/>`, num(p.xPx(pos)), num(p.yPx(y)), num(pointRadius))
}

func pathStep(first bool, x, y float64) string {
	cmd := "L"
	if first {
		cmd = "M"
	}
	return cmd + num(x) + " " + num(y)
}

// niceTicks returns evenly spaced round values covering [lo, hi] and the
// decimals their labels need.
func niceTicks(lo, hi float64, count int) ([]float64, int) {
	if lo == hi {
		lo, hi = lo-1, hi+1
	}
	raw := (hi - lo) / float64(count)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * mag
	for _, m := range []float64{1, 2, 5} {
		if raw <= m*mag {
			step = m * mag
			break
		}
	}
	start, end := math.Floor(lo/step), math.Ceil(hi/step)
	if !(step > 0) || math.IsInf(step, 0) || end-start > 4*float64(count) {
		return []float64{lo, hi}, 2
	}
	var ticks []float64
	for i := start; i <= end; i++ {
		ticks = append(ticks, i*step)
	}
	return ticks, min(12, max(0, int(-math.Floor(math.Log10(step)+1e-9))))
}

// formatNumber prints v with fixed decimals and thousands separators.
func formatNumber(v float64, decimals int) string {
	s := strconv.FormatFloat(v, 'f', decimals, 64)
	if strings.Trim(s, "-0.") == "" {
		s = strings.TrimPrefix(s, "-")
	}
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	var g strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			g.WriteByte(',')
		}
		g.WriteRune(c)
	}
	if hasFrac {
		return sign + g.String() + "." + frac
	}
	return sign + g.String()
}

func num(v float64) string {
	s := strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
	if s == "-0" {
		return "0"
	}
	return s
}

func textWidth(s string) float64 { return float64(utf8.RuneCountInString(s)) * charWidth }

func truncate(s string, n int) string {
	if n < 1 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func esc(s string) string { return html.EscapeString(s) }
