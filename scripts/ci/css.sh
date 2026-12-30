#!/bin/sh
# Build internal/ui/static/css/app.css in CI images without mise: download the
# pinned Tailwind standalone CLI (checksum verified), then run it.
# Keep the version in step with mise.toml (internal/ui/design_test.go checks).
set -eu

TAILWIND_VERSION=4.3.3
case "$(uname -m)" in
  x86_64) asset=x64; sum=dc61b3ac6b8c9ca874c0cc4c57b2409791a64c5540404ca5f5367360babc313a ;;
  aarch64 | arm64) asset=arm64; sum=55fd0b241214eff3de1e8ee4f22796662f2d2e7a49bcfca7477cfd0bac398195 ;;
  *) echo "css.sh: no Tailwind CLI for $(uname -m)" >&2; exit 1 ;;
esac

bin="${TMPDIR:-/tmp}/tailwindcss-${TAILWIND_VERSION}-linux-${asset}"
if [ ! -x "$bin" ]; then
  curl -fsSL -o "$bin" "https://github.com/tailwindlabs/tailwindcss/releases/download/v${TAILWIND_VERSION}/tailwindcss-linux-${asset}"
  echo "$sum  $bin" | sha256sum -c -
  chmod +x "$bin"
fi
"$bin" --input internal/ui/css/app.css --output internal/ui/static/css/app.css --minify
