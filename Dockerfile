# syntax=docker/dockerfile:1@sha256:4edf897a3ffa55b89f906fc8cc78afdb3f1834cc9c7083565e611a8a7d5fe99e

# ---- css: the Tailwind standalone CLI builds internal/ui/static/css/app.css.
# The output is the same on every platform, so it runs on the build host.
# Keep the version in step with mise.toml (internal/ui/design_test.go checks). ----
FROM --platform=$BUILDPLATFORM alpine:3.22@sha256:2e0b81d60597f449baa56dc25d355367869d2dca4cd57e866f1e2b52af3eb55f AS css
ARG TAILWIND_VERSION=4.3.3
ARG TAILWIND_SHA256_AMD64=a04d34ceacc8f52cbe8920ad846cdeb61d3d0021dba32db0d1f77c9d9fad7a6c
ARG TAILWIND_SHA256_ARM64=71ea4be79c9de9827545682df3e040053fb535d37c71ed2cfdedf9385a0868e0
ARG BUILDARCH
# The musl CLI is a compiled Bun binary: it links libstdc++ and libgcc.
RUN apk add --no-cache libstdc++=14.2.0-r6 libgcc=14.2.0-r6 \
 && case "$BUILDARCH" in \
      amd64) asset=x64-musl; sum=$TAILWIND_SHA256_AMD64 ;; \
      arm64) asset=arm64-musl; sum=$TAILWIND_SHA256_ARM64 ;; \
      *) echo "no Tailwind CLI for $BUILDARCH" >&2; exit 1 ;; \
    esac \
 && wget -qO /usr/local/bin/tailwindcss "https://github.com/tailwindlabs/tailwindcss/releases/download/v${TAILWIND_VERSION}/tailwindcss-linux-${asset}" \
 && echo "$sum  /usr/local/bin/tailwindcss" | sha256sum -c - \
 && chmod +x /usr/local/bin/tailwindcss
WORKDIR /src
COPY internal ./internal
RUN tailwindcss --input internal/ui/css/app.css --output /out/app.css --minify

# Fetch only the toolchain and locked dependencies with network access.
FROM --platform=$BUILDPLATFORM node:26.4.0-bookworm-slim@sha256:ec82d089a8ae2cf02628da7b34ea57dc357b24db724d557fe2d240e6beb659c1 AS frontend-deps
ADD --checksum=sha256:d1eab2433172661cc36a18ec85fce93f771db1962717329cc01ec9c2824ca24f https://registry.npmjs.org/pnpm/-/pnpm-11.24.0.tgz /tmp/pnpm.tgz
RUN mkdir /opt/pnpm && tar -xzf /tmp/pnpm.tgz -C /opt/pnpm --strip-components=1 \
 && ln -s pnpm.mjs /opt/pnpm/bin/pnpm
ENV PATH=/opt/pnpm/bin:$PATH CI=true
WORKDIR /src/frontend
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile --ignore-scripts

FROM frontend-deps AS frontend
COPY internal/ui/css/ /src/internal/ui/css/
COPY internal/ui/icons/ /src/internal/ui/icons/
COPY internal/ui/static/fonts/ /src/internal/ui/static/fonts/
COPY internal/ui/static/js/ /src/internal/ui/static/js/
COPY frontend/ ./
RUN --network=none pnpm run build && test -s ../internal/ui/static/spa/manifest.json

# ---- build: static, CGO-free binaries (pgx is pure Go) ----
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETARCH
WORKDIR /src

# Dependencies first so source edits reuse the module layer.
COPY go.mod go.sum ./
RUN --mount=type=cache,id=arto-image-gomod-${TARGETARCH},target=/go/pkg/mod,sharing=locked \
    go mod download

COPY . .
COPY --from=css /out/app.css internal/ui/static/css/app.css
COPY --from=frontend /src/internal/ui/static/spa/ internal/ui/static/spa/
ARG VERSION=dev
RUN --mount=type=cache,id=arto-image-gomod-${TARGETARCH},target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,id=arto-image-gobuild-${TARGETARCH},target=/root/.cache/go-build,sharing=locked \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/arto ./cmd/arto \
 && go run ./tools/release notices -out /out/THIRD-PARTY-NOTICES.txt /out/arto

# ---- arto: the web app, distroless static, nonroot. ----
# The image ships no configuration: mount a TOML file and pass -config
# (docs/storage.md), e.g.
#   docker run -v ./arto.toml:/etc/arto/config.toml:ro -e ARTO_DATABASE_URL=... \
#     arto:dev -config /etc/arto/config.toml
# with [storage.data] backend = "postgres", url = "${ARTO_DATABASE_URL}". Files
# live outside the database: set [storage.files] to S3, or to a path on a
# volume the nonroot user (65532) can write. The schema migrates on start.
# The first boot logs the one-time setup URL for the first admin. Accounts are
# invite-only; to require Google, turn off password signup in Admin > Settings
# after setup (default on).
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS arto
ARG VERSION=dev
LABEL org.opencontainers.image.title="arto" \
      org.opencontainers.image.description="One artifact library for all your agents" \
      org.opencontainers.image.source="https://github.com/flexdinesh/arto" \
      org.opencontainers.image.version="${VERSION}"

COPY --from=build /out/arto /arto
COPY LICENSE /licenses/LICENSE
COPY --from=build /out/THIRD-PARTY-NOTICES.txt /licenses/THIRD-PARTY-NOTICES.txt

EXPOSE 8080
USER nonroot:nonroot
# No HEALTHCHECK: distroless has no shell/curl. Orchestrators probe /healthz and /readyz.
ENTRYPOINT ["/arto"]
