# syntax=docker/dockerfile:1@sha256:4edf897a3ffa55b89f906fc8cc78afdb3f1834cc9c7083565e611a8a7d5fe99e

ARG VALIDATION_ASSETS=no-ui
ARG VALIDATION_MODULES=modules
ARG VALIDATION_PREPARED=prepared
ARG VALIDATION_RUNTIME=toolchain

FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS toolchain
RUN rm -f /etc/apt/sources.list.d/* \
 && printf '%s\n' \
      'deb [check-valid-until=no] https://snapshot.debian.org/archive/debian/20261101T000000Z bookworm main' \
      'deb [check-valid-until=no] https://snapshot.debian.org/archive/debian-security/20261101T000000Z bookworm-security main' \
      > /etc/apt/sources.list \
 && printf '%s\n' 'Acquire::Retries "3";' 'Acquire::https::Timeout "30";' > /etc/apt/apt.conf.d/80-validation \
 && apt-get update \
 && apt-get install -y --no-install-recommends python3 \
 && rm -rf /var/lib/apt/lists/*
RUN useradd -m -u 1000 validator \
 && install -d -o validator -g validator /src /artifacts /home/validator/tmp /home/validator/.cache \
 && install -d -m 0700 -o validator -g validator /home/validator/run
ENV HOME=/home/validator TMPDIR=/home/validator/tmp XDG_RUNTIME_DIR=/home/validator/run \
    GOPATH=/home/validator/go GOMODCACHE=/opt/go-modules GOCACHE=/home/validator/.cache/go-build \
    GOTOOLCHAIN=local GOMAXPROCS=2 CGO_ENABLED=1 PYTHONDONTWRITEBYTECODE=1
WORKDIR /src

FROM toolchain AS browser
RUN apt-get update \
 && apt-get install -y --no-install-recommends chromium chromium-sandbox \
 && rm -rf /var/lib/apt/lists/*
ENV ARTO_BROWSER_NO_SANDBOX=1 ARTO_BROWSER_REQUIRED=1 ARTO_BROWSER_BINARY=/usr/bin/chromium

FROM toolchain AS installer-runtime
RUN apt-get update \
 && apt-get install -y --no-install-recommends libgtk-3-0 libwebkit2gtk-4.1-0 \
 && rm -rf /var/lib/apt/lists/*
ENV ARTO_TEST_REQUIRE_DESKTOP=1

FROM toolchain AS workflow-runtime
ARG TARGETARCH
RUN case "$TARGETARCH" in \
      amd64) asset=x64; sum=0d41b60745a6273a80089c86f80d8729042d2f57f87fda70aecc7d1c3ffbd3be ;; \
      arm64) asset=arm64; sum=c5a49a47f8184f5649f3d8685b408bd72325a823f41cf618c60f3ffc303090a1 ;; \
      *) echo "no mise for $TARGETARCH" >&2; exit 1 ;; \
    esac \
 && curl -fsSL "https://github.com/jdx/mise/releases/download/v2026.10.18/mise-v2026.10.18-linux-${asset}.tar.gz" -o /tmp/mise.tar.gz \
 && echo "$sum  /tmp/mise.tar.gz" | sha256sum -c - \
 && tar -xzf /tmp/mise.tar.gz -C /tmp \
 && install /tmp/mise/bin/mise /usr/local/bin/mise \
 && rm -rf /tmp/mise /tmp/mise.tar.gz
ENV MISE_AUTO_INSTALL=false MISE_DISABLE_TOOLS=go,node,pnpm,aqua:tailwindlabs/tailwindcss,svu MISE_TRUSTED_CONFIG_PATHS=/src

# Fetch only the toolchain and locked dependencies with network access.
FROM node:26.4.0-bookworm-slim@sha256:ec82d089a8ae2cf02628da7b34ea57dc357b24db724d557fe2d240e6beb659c1 AS frontend-deps
ADD --checksum=sha256:d1eab2433172661cc36a18ec85fce93f771db1962717329cc01ec9c2824ca24f https://registry.npmjs.org/pnpm/-/pnpm-11.24.0.tgz /tmp/pnpm.tgz
RUN mkdir /opt/pnpm && tar -xzf /tmp/pnpm.tgz -C /opt/pnpm --strip-components=1 \
 && ln -s pnpm.mjs /opt/pnpm/bin/pnpm
ENV PATH=/opt/pnpm/bin:$PATH CI=true
WORKDIR /src/frontend
COPY source/frontend/package.json source/frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile --ignore-scripts

FROM frontend-deps AS frontend
COPY source/internal/ui/css/ /src/internal/ui/css/
COPY source/internal/ui/icons/ /src/internal/ui/icons/
COPY source/internal/ui/static/fonts/ /src/internal/ui/static/fonts/
COPY source/internal/ui/static/js/ /src/internal/ui/static/js/
COPY source/frontend/ ./
RUN --network=none pnpm run build && test -s ../internal/ui/static/spa/manifest.json

# Only the frontend check runner needs Node. Go groups receive built assets.
FROM toolchain AS frontend-runtime
COPY --from=frontend-deps /usr/local/bin/node /usr/local/bin/node
COPY --from=frontend-deps /opt/pnpm/ /opt/pnpm/
COPY --from=frontend-deps --chown=1000:1000 /src/frontend/node_modules/ /src/frontend/node_modules/
ENV PATH=/opt/pnpm/bin:$PATH CI=true

FROM toolchain AS css-toolchain
ARG TARGETARCH
RUN case "$TARGETARCH" in \
      amd64) asset=x64; sum=dc61b3ac6b8c9ca874c0cc4c57b2409791a64c5540404ca5f5367360babc313a ;; \
      arm64) asset=arm64; sum=55fd0b241214eff3de1e8ee4f22796662f2d2e7a49bcfca7477cfd0bac398195 ;; \
      *) echo "no Tailwind CLI for $TARGETARCH" >&2; exit 1 ;; \
    esac \
 && curl -fsSL "https://github.com/tailwindlabs/tailwindcss/releases/download/v4.3.3/tailwindcss-linux-${asset}" -o /usr/local/bin/tailwindcss \
 && echo "$sum  /usr/local/bin/tailwindcss" | sha256sum -c - \
 && chmod 0755 /usr/local/bin/tailwindcss

FROM css-toolchain AS css
COPY --from=validation_css . /src/
RUN --network=none tailwindcss --input internal/ui/css/app.css --output /out/internal/ui/static/css/app.css --minify

FROM css AS ui
COPY --from=frontend /src/internal/ui/static/spa/ /out/internal/ui/static/spa/

FROM toolchain AS no-ui
RUN mkdir /out

FROM ${VALIDATION_ASSETS} AS assets

# Immutable dependency layers depend on lockfiles alone. The desktop module
# replaces the main module with a relative local path.
FROM toolchain AS modules
COPY go.mod go.sum /locks/
RUN cd /locks && go mod download

FROM modules AS desktop-modules
COPY desktop/app/go.mod desktop/app/go.sum /locks/desktop/app/
RUN cd /locks/desktop/app && go mod download all

FROM ${VALIDATION_MODULES} AS inputs
COPY --chown=1000:1000 source/ /src/
COPY --from=assets --chown=1000:1000 /out/ /src/
ENV GOPROXY=off GOSUMDB=off

FROM inputs AS prepared
ARG TARGETARCH
ARG VALIDATION_GROUP
ARG ARTO_VALIDATION_TEST_ARGS=[]
ARG ARTO_VALIDATION_PACKAGES=[]
ARG ARTO_VALIDATION_E2E=0
USER 1000:1000
RUN --network=none --mount=type=cache,id=arto-validation-go1.27-linux-${TARGETARCH}-build-v2,target=/home/validator/.cache/go-build,uid=1000,gid=1000,sharing=locked \
    mkdir -p /home/validator/prepared && python3 scripts/validation/prepare.py "$VALIDATION_GROUP"

FROM prepared AS installer-prepared
ARG TARGETARCH
RUN --network=none --mount=type=cache,id=arto-validation-go1.27-linux-${TARGETARCH}-build-v2,target=/home/validator/.cache/go-build,uid=1000,gid=1000,sharing=locked \
    go test -count=1 -run '^TestBuildInstallerFixtures$' ./tools/release -args -installer-fixtures /home/validator/prepared/installer

FROM ${VALIDATION_PREPARED} AS binaries

FROM ${VALIDATION_RUNTIME} AS runner
COPY --link --from=inputs /opt/go-modules/ /opt/go-modules/
COPY --link --from=inputs --chown=1000:1000 /src/ /src/
COPY --link --from=binaries --chown=1000:1000 /home/validator/prepared/ /home/validator/prepared/
ENV GOPROXY=off GOSUMDB=off
USER 1000:1000
