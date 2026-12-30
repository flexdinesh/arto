# 0008. Diagrams compiled at write time with Ondine

Status: accepted (supersedes the Mermaid part of ADR 0004)

## Context

ADR 0004 vendored Mermaid (about 5.5MB of JS) and rendered ```` ```mermaid ```` fences in the
browser: no diagrams without JS, a re-render on every theme change, and token colours resolved to
sRGB in script. [Ondine](https://ondine.sh) compiles Mermaid syntax to SVG in Rust and recommends
compiling ahead of time, so pages ship SVG instead of a renderer. It is published as WebAssembly
modules with no imports and a four-export ABI (`memory`, `alloc`, `render`, `reset`).

## Decision

- Vendor Ondine's size-optimized `all.wasm` (every diagram type) under `internal/diagram/ondine/`
  with its `LICENSE.txt` and `VERSION.txt`, and run it with wazero (pure Go, no CGO). The module
  compiles once, lazily, on the first render; one instance serves calls in turn.
- `markdown.Render` replaces each mermaid fence with
  `<div class="ondine-diagram" data-ondine-diagram="<type>"><svg>…</svg></div>`, like Ondine's
  remark plugin, at write time (ADR 0002). Element IDs get a per-diagram prefix. The compiler gets
  no clock, so output is deterministic and gantt charts draw no "today" marker.
- The SVG is inserted after sanitizing, because bluemonday cannot keep SVG. Ondine's output is
  trusted: it escapes labels and drops script URLs. Diagram links keep http(s) only, opened like
  other external post links (`target="_blank" rel="nofollow noopener"`); others are unwrapped.
- A diagram that fails to render never fails the write: the fence stays a code block followed by a
  "could not be rendered" note.
- Diagrams are themed by CSS only: `.ondine-diagram` maps `--ondine-*` to the design tokens, so a
  theme change needs no re-render. Labels use the page's mono (Ondine measures 0.6em per
  character). The SVG keeps its natural width and shrinks to fit the column.
- Diagram SVGs carry style attributes, so CSP keeps `'unsafe-inline'` for styles.

## Consequences

- Diagrams work without JavaScript; the vendored Mermaid and `js/diagrams.js` are gone. The binary
  carries about 1.5MB of WebAssembly instead of 5.5MB of JS.
- A process pays about 0.5s to compile the module on its first diagram (more under `-race`);
  each diagram then takes well under a millisecond.
- Ondine is young (0.0.3). Upgrading means replacing `all.wasm`, updating `VERSION.txt`, checking
  the ABI against Ondine's `dist/internal/Wasm.js` and bumping `markdown.Version`. An escaping bug
  in Ondine would reach stored post HTML.
- Wide diagrams shrink without a floor, so very wide ones get small text on phones; authors are
  told to prefer top-down layouts.
