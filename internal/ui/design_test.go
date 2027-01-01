package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The design system lint: the stylesheet sources in css/ take every colour,
// font size, tracking, leading and duration from tokens.css, and templates use
// only classes the built stylesheet defines, with no off-scale escape hatches.
// The dev catalog (cmd/devui) follows the same rules with its own devui.css.

// devui is the catalog's directory, relative to this package.
const devui = "../../cmd/devui"

const tokensFile = "tokens.css"

var (
	cssComment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssDecl     = regexp.MustCompile(`([a-z-]+)\s*:\s*([^;{}]+)`)
	cssVarDecl  = regexp.MustCompile(`(--[a-z0-9-]+)\s*:\s*([^;{}]+);`)
	cssVarRef   = regexp.MustCompile(`^var\((--[a-z0-9-]+)\)$`)
	literalHex  = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	literalFunc = regexp.MustCompile(`\b(rgba?|hsla?|hwb|lab|lch|oklab|oklch)\(`)
	lengthUnit  = regexp.MustCompile(`(^|[\s(,])-?[0-9.]+(rem|px)\b`)
	duration    = regexp.MustCompile(`(^|[\s(,])([0-9.]+)(ms|s)\b`)
	stripVars   = regexp.MustCompile(`var\([^()]*(\([^()]*\))?[^()]*\)`)
	classAttr   = regexp.MustCompile(`\sclass="((?:\{\{.*?\}\}|[^"])*)"`)
	styleAttr   = regexp.MustCompile(`\sstyle="([^"]*)"`)
	tmplAction  = regexp.MustCompile(`\{\{.*?\}\}`)
	cssClassSel = regexp.MustCompile(`\.((?:[A-Za-z0-9_-]|\\.)+)`)
	unescapeSel = regexp.MustCompile(`\\(.)`)
	opacityMod  = regexp.MustCompile(`/[0-9]+$`)
	classProp   = regexp.MustCompile(`"class" "([^"]*)"`)
	envCall     = regexp.MustCompile(`\benv\(`)
)

// TestTailwindVersionInStep keeps the CLI pinned to one version everywhere
// it is installed: mise (dev, GitHub CI), the Dockerfile and the validation
// CSS script.
func TestTailwindVersionInStep(t *testing.T) {
	pins := map[string]*regexp.Regexp{
		"../../mise.toml":         regexp.MustCompile(`"aqua:tailwindlabs/tailwindcss"\s*=\s*"([0-9.]+)"`),
		"../../Dockerfile":        regexp.MustCompile(`ARG TAILWIND_VERSION=([0-9.]+)`),
		"../../scripts/ci/css.sh": regexp.MustCompile(`TAILWIND_VERSION=([0-9.]+)`),
	}
	versions := map[string]string{}
	for file, re := range pins {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		m := re.FindSubmatch(data)
		if m == nil {
			t.Fatalf("%s: no Tailwind version pin found", file)
		}
		versions[file] = string(m[1])
	}
	want := versions["../../mise.toml"]
	for file, v := range versions {
		if v != want {
			t.Errorf("%s pins Tailwind %s, mise.toml pins %s; update the version and checksums together", file, v, want)
		}
	}
}

func TestAppCSSIsBuilt(t *testing.T) {
	if a, ok := assets["css/app.css"]; !ok || len(a.data) == 0 {
		t.Fatal("internal/ui/static/css/app.css is missing: run `mise run css` (Tailwind builds it from internal/ui/css)")
	}
}

// tokenScale maps resolved values ("0.8125rem", "1.5", "160ms") to the
// semantic token names in tokens.css that hold them, by prefix.
type tokenScale map[string][]string

func loadTokens(t *testing.T) (vars map[string]string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("css", tokensFile))
	if err != nil {
		t.Fatal(err)
	}
	vars = map[string]string{}
	for _, m := range cssVarDecl.FindAllStringSubmatch(cssComment.ReplaceAllString(string(data), ""), -1) {
		if _, seen := vars[m[1]]; !seen {
			vars[m[1]] = strings.TrimSpace(m[2])
		}
	}
	return vars
}

func resolve(vars map[string]string, v string) string {
	for range 4 {
		m := cssVarRef.FindStringSubmatch(v)
		if m == nil {
			return v
		}
		next, ok := vars[m[1]]
		if !ok {
			return v
		}
		v = next
	}
	return v
}

func scale(vars map[string]string, prefix string) tokenScale {
	s := tokenScale{}
	for name, v := range vars {
		// --text-meta--line-height is a sub-property, not a step of the scale.
		if strings.HasPrefix(name, prefix) && !strings.Contains(name[2:], "--") {
			val := resolve(vars, v)
			s[val] = append(s[val], name)
		}
	}
	for _, names := range s {
		sort.Strings(names)
	}
	return s
}

func (s tokenScale) suggest(value, kind string) string {
	if names, ok := s[value]; ok {
		return fmt.Sprintf("use var(%s)", strings.Join(names, ") or var("))
	}
	all := make([]string, 0, len(s))
	for _, names := range s {
		all = append(all, names...)
	}
	sort.Strings(all)
	return fmt.Sprintf("no %s token holds %s; pick one of %s or add a token to %s", kind, value, strings.Join(all, ", "), tokensFile)
}

func TestCSSUsesTokens(t *testing.T) {
	vars := loadTokens(t)
	sizes := scale(vars, "--text-")
	tracking := scale(vars, "--tracking-")
	leading := scale(vars, "--leading-")
	durations := scale(vars, "--duration-")
	colours := tokenScale{}
	for name, v := range vars {
		if strings.HasPrefix(name, "--color-") {
			val := resolve(vars, v)
			colours[val] = append(colours[val], name)
		}
	}

	files := cssSources(t)
	for _, file := range files {
		if filepath.Base(file) == tokensFile {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(data)
		faces := fontFace.FindAllStringIndex(src, -1)
		for _, m := range cssDecl.FindAllStringSubmatchIndex(cssComment.ReplaceAllStringFunc(src, blank), -1) {
			prop, value := src[m[2]:m[3]], strings.TrimSpace(src[m[4]:m[5]])
			if strings.HasPrefix(prop, "--") || strings.HasPrefix(value, "//") {
				continue
			}
			inFace := slices.ContainsFunc(faces, func(f []int) bool { return m[0] >= f[0] && m[0] < f[1] })
			line := 1 + strings.Count(src[:m[0]], "\n")
			bare := stripVars.ReplaceAllString(value, "")
			at := fmt.Sprintf("%s:%d: %s: %s", file, line, prop, value)
			if h := literalHex.FindString(bare); h != "" || literalFunc.MatchString(bare) {
				hint := "use a --color-* token"
				if names := colours[h]; len(names) > 0 {
					sort.Strings(names)
					hint = "use var(" + strings.Join(names, ") or var(") + ")"
				}
				t.Errorf("%s: literal colour; %s", at, hint)
			}
			if strings.HasSuffix(prop, "radius") && !keyword(bare) {
				t.Errorf("%s: use a radius token such as var(--radius-control) or 0", at)
			}
			if prop == "box-shadow" && !flatShadow(bare) {
				t.Errorf("%s: surfaces are flat; use none, an inset hairline (inset 0 -1px 0 var(--color-border)) or the focus ring (0 0 0 1px var(--color-focus))", at)
			}
			if (prop == "font-family" || prop == "font") && !inFace && strings.TrimSpace(bare) != "" && !keyword(bare) {
				t.Errorf("%s: use a font token such as var(--font-ui), var(--font-prose) or var(--font-mono)", at)
			}
			switch prop {
			case "font-size":
				if lengthUnit.MatchString(bare) || strings.HasPrefix(bare, "clamp(") {
					t.Errorf("%s: %s", at, sizes.suggest(value, "--text-*"))
				}
			case "font-weight":
				if !inFace && !keyword(bare) {
					t.Errorf("%s: use var(--font-weight-normal), medium, semibold or bold", at)
				}
			case "letter-spacing":
				if !keyword(bare) {
					t.Errorf("%s: %s", at, tracking.suggest(value, "--tracking-*"))
				}
			case "line-height":
				if !keyword(bare) {
					t.Errorf("%s: %s", at, leading.suggest(value, "--leading-*"))
				}
			case "transition", "transition-duration", "transition-delay",
				"animation", "animation-duration", "animation-delay":
				for _, d := range duration.FindAllStringSubmatch(bare, -1) {
					if n, err := strconv.ParseFloat(d[2], 64); err == nil && n == 0 {
						continue
					}
					t.Errorf("%s: %s", at, durations.suggest(d[2]+d[3], "--duration-*"))
				}
			}
		}
	}
}

// TestIconsUseTheSizeScale keeps interface icons and format marks on the five
// --icon-* sizes (or a component token that names one).
func TestIconsUseTheSizeScale(t *testing.T) {
	iconRule := regexp.MustCompile(`(?m)^[^{}\n]*(?:\.icon(?:--[a-z]+)?|\.format__mark|\.group-mark)\s*\{([^}]*)\}`)
	literal := regexp.MustCompile(`(?:^|[;\s])(?:width|height):\s*[\d.]+(?:rem|em|px)`)
	for _, file := range cssSources(t) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range iconRule.FindAllStringSubmatch(string(data), -1) {
			if literal.MatchString(m[1]) {
				t.Errorf("%s: %s: use an --icon-* size", file, strings.TrimSpace(m[0]))
			}
		}
	}
}

// TestSafeAreasComeFromTokens keeps env(safe-area-inset-*) in tokens.css:
// rules read --safe-top, --safe-right, --safe-bottom and --safe-left, so the
// insets have one definition and one fallback.
func TestSafeAreasComeFromTokens(t *testing.T) {
	for _, file := range cssSources(t) {
		if filepath.Base(file) == tokensFile {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := cssComment.ReplaceAllStringFunc(string(data), blank)
		for _, m := range envCall.FindAllStringIndex(src, -1) {
			line := 1 + strings.Count(src[:m[0]], "\n")
			t.Errorf("%s:%d: env() outside %s; use var(--safe-top), var(--safe-right), var(--safe-bottom) or var(--safe-left)", file, line, tokensFile)
		}
	}
}

// TestCSSVarsAreDefined catches a var() whose token was renamed or never
// existed: an undefined custom property silently drops the declaration.
func TestCSSVarsAreDefined(t *testing.T) {
	defined := map[string]bool{}
	var sources []string
	files := cssSources(t)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := cssComment.ReplaceAllString(string(data), "")
		sources = append(sources, src)
		for _, m := range cssVarDecl.FindAllStringSubmatch(src, -1) {
			defined[m[1]] = true
		}
	}
	// Properties set at runtime: inline styles in templates (every
	// declaration), setProperty in JS.
	runtime := regexp.MustCompile(`setProperty\("(--[a-z0-9-]+)`)
	inline := regexp.MustCompile(`(?:^|;)\s*(--[a-z0-9-]+)\s*:`)
	js, err := filepath.Glob(filepath.Join("static", "js", "*.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range append(templateFiles(t), js...) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range runtime.FindAllStringSubmatch(string(data), -1) {
			defined[m[1]] = true
		}
		for _, attr := range styleAttr.FindAllStringSubmatch(string(data), -1) {
			for _, m := range inline.FindAllStringSubmatch(attr[1], -1) {
				defined[m[1]] = true
			}
		}
	}
	ref := regexp.MustCompile(`var\((--[a-z0-9-]+)\s*(,)?`)
	for i, src := range sources {
		for _, m := range ref.FindAllStringSubmatch(src, -1) {
			if !defined[m[1]] && m[2] == "" && !strings.HasPrefix(m[1], "--tw-") {
				t.Errorf("%s: var(%s) is not defined in css/ (renamed token?)", files[i], m[1])
			}
		}
	}
}

func blank(s string) string { return strings.Repeat(" ", len(s)) }

// fontFace matches an @font-face block, where font-family names a face.
var fontFace = regexp.MustCompile(`@font-face\s*\{[^}]*\}`)

// flatShadow reports whether a box-shadow (vars stripped) is none, inset
// hairlines or the 0 0 0 1px focus ring: never a drop shadow.
func flatShadow(v string) bool {
	for part := range strings.SplitSeq(v, ",") {
		p := strings.TrimSpace(part)
		if !keyword(p) && p != "none" && !strings.HasPrefix(p, "inset ") && !strings.HasPrefix(p, "0 0 0 1px") {
			return false
		}
	}
	return true
}

// cssSources lists the stylesheet sources the lint covers: css/ and the
// catalog's devui.css.
func cssSources(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, pattern := range []string{filepath.Join("css", "*.css"), filepath.Join(devui, "*.css")} {
		m, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) == 0 {
		t.Fatal("no stylesheet sources in css/")
	}
	return files
}

// classesIn returns the class names a stylesheet's selectors use.
func classesIn(css string) map[string]bool {
	out := map[string]bool{}
	for _, m := range cssClassSel.FindAllStringSubmatch(css, -1) {
		out[unescapeSel.ReplaceAllString(m[1], "$1")] = true
	}
	return out
}

// keyword reports whether a tracking or leading value is a token reference
// or a keyword rather than a literal.
func keyword(v string) bool {
	return slices.Contains([]string{"", "0", "inherit", "normal", "initial", "unset"}, strings.TrimSpace(v))
}

func templateFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, pattern := range []string{"templates/*.html", "pwa/*.html", "../*/templates/*.html", devui + "/templates/*.html"} {
		m, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) == 0 {
		t.Fatal("no templates found")
	}
	return files
}

// staticClasses returns the class names written literally in a class
// attribute. Template actions are removed; a name glued to an output action
// (status--{{.Kind}}) is dynamic and skipped.
func staticClasses(attr string) []string {
	var out []string
	for _, chunk := range strings.Fields(tmplAction.ReplaceAllStringFunc(attr, func(a string) string {
		if control(a) {
			return " "
		}
		return "\x00"
	})) {
		if !strings.Contains(chunk, "\x00") {
			out = append(out, chunk)
		}
	}
	return out
}

func control(action string) bool {
	body := strings.TrimSpace(strings.Trim(action, "{}-"))
	for _, kw := range []string{"if ", "else", "end", "range ", "with ", "/*"} {
		if strings.HasPrefix(body, kw) {
			return true
		}
	}
	return false
}

func TestTemplateClassesStayOnTheScale(t *testing.T) {
	for _, file := range templateFiles(t) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(data)
		for _, m := range classAttr.FindAllStringSubmatchIndex(src, -1) {
			line := 1 + strings.Count(src[:m[0]], "\n")
			for _, c := range staticClasses(src[m[2]:m[3]]) {
				switch {
				case strings.ContainsAny(c, "[]"):
					t.Errorf("%s:%d: class %q uses an arbitrary value; use a token utility or add a token to css/%s", file, line, c, tokensFile)
				case strings.HasPrefix(c, "dark:") || strings.Contains(c, ":dark:"):
					t.Errorf("%s:%d: class %q uses dark:; colours follow the theme through light-dark() tokens", file, line, c)
				case opacityMod.MatchString(c):
					t.Errorf("%s:%d: class %q uses an opacity modifier; use a semantic colour token (e.g. accent-wash)", file, line, c)
				}
			}
		}
		for _, m := range styleAttr.FindAllStringSubmatchIndex(src, -1) {
			line := 1 + strings.Count(src[:m[0]], "\n")
			style := tmplAction.ReplaceAllString(src[m[2]:m[3]], "x")
			for decl := range strings.SplitSeq(style, ";") {
				if name, _, _ := strings.Cut(decl, ":"); strings.TrimSpace(name) != "" && !strings.HasPrefix(strings.TrimSpace(name), "--") {
					t.Errorf("%s:%d: inline style sets %q; inline styles may only set custom properties", file, line, strings.TrimSpace(name))
				}
			}
		}
	}
}

func TestTemplateClassesExist(t *testing.T) {
	a, ok := assets["css/app.css"]
	if !ok {
		t.Skip("app.css not built; TestAppCSSIsBuilt reports it")
	}
	defined := classesIn(string(a.data))
	// The catalog's templates may also use its own devui.css.
	catalog, err := os.ReadFile(filepath.Join(devui, "devui.css"))
	if err != nil {
		t.Fatal(err)
	}
	catalogDefined := classesIn(string(catalog))
	for c := range defined {
		catalogDefined[c] = true
	}
	for _, file := range templateFiles(t) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(data)
		defined := defined
		if strings.HasPrefix(file, devui) {
			defined = catalogDefined
		}
		// class="…" attributes, and "class" "…" props passed to ui partials.
		for _, m := range append(classAttr.FindAllStringSubmatchIndex(src, -1), classProp.FindAllStringSubmatchIndex(src, -1)...) {
			line := 1 + strings.Count(src[:m[0]], "\n")
			for _, c := range staticClasses(src[m[2]:m[3]]) {
				if !defined[c] {
					t.Errorf("%s:%d: class %q is not defined in app.css (typo, off-scale utility, or a stale class); run `mise run css` after adding it", file, line, c)
				}
			}
		}
	}
}
