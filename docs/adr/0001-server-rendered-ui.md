# 0001. Server-rendered UI without a JS build

Status: accepted for Go pages. [ADR 0009](0009-tailwind-design-tokens.md) adds the CSS build.
[ADR 0055](0055-react-app.md) supersedes the rendering and JS build rules for React routes.

## Context
The public site must be fast on phones, indexable and shareable (OpenGraph), and the project's
tooling is Go-only. The admin UI is a small CRUD surface.

## Decision
Render all pages with Go `html/template`. Ship hand-written CSS and a little vanilla JS, embedded in
the binary (`internal/ui`). JS only enhances (infinite scroll via HTML fragments); every page works
without it. No Node, bundler or SPA.

## Consequences
- Single binary, no frontend build step, no hydration cost; SEO works by default.
- Rich client interactions are deliberately limited; complex admin editing is out of scope.
- Fragment endpoints (`/_/…`) return the same partial templates the full pages use.
