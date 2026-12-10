# ==============================================================================
# Replacearr — Public Production Multi-Stage Dockerfile
# Stage 1: Build React SPA Frontend
# Stage 2: Build Static Go Binary + Bundled Go Plugins
# Stage 3: Minimal Alpine Linux Runtime with PUID/PGID Support
# ==============================================================================

# ------------------------------------------------------------------------------
# Stage 1: Web UI Builder
# ------------------------------------------------------------------------------
FROM node:24-alpine@sha256:0b019592717d952c939500c73f855a8441f7b6d0b9ad4b4cdcaf086c7de477c4 AS web-builder

WORKDIR /app/web
COPY web/package*.json ./
RUN npm ci

COPY web/ ./
RUN npm run build

# ------------------------------------------------------------------------------
# Stage 2: Go Binary & Plugin Builder
# ------------------------------------------------------------------------------
FROM golang:1.27-alpine@sha256:cf2fc05a29c7c40e7e14c6528ed5ca016d2b82daa1104c8004d9679589c7ed4d AS go-builder

# Optional overrides; when empty, the root VERSION file is used.
ARG VERSION=
ARG COMMIT=prod

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Embed compiled React frontend into internal/webui/dist
RUN rm -rf internal/webui/dist && mkdir -p internal/webui/dist
COPY --from=web-builder /app/web/dist/ ./internal/webui/dist/

# Compile main Replacearr static binary.
# Example plugins (including the Torznab demo indexer) stay under examples/
# and are not bundled into the production image.
# Product version comes from the root VERSION file unless --build-arg VERSION= is set.
#
# Dockerfile RUN env-substitution rewrites $NAME / ${NAME} for ARGs (and empties
# unknown names) before the shell runs. Escaping with $$ is NOT safe here: in RUN
# lines Docker does not turn $$ into $, so the shell sees $$ as its PID and
# $$APP_VERSION becomes "1APP_VERSION". Prefer ${ARG} for build-args and $(cmd)
# for shell values that must be expanded at build time.
RUN mkdir -p /out/plugins && \
    ( [ -n "${VERSION}" ] && printf '%s' "${VERSION}" || tr -d '[:space:]' < VERSION ) > /tmp/app_version && \
    CGO_ENABLED=0 go build \
      -ldflags="-s -w -X main.Version=$(cat /tmp/app_version) -X main.Commit=${COMMIT} -X main.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      -o /out/replacearr ./cmd/replacearr

# ------------------------------------------------------------------------------
# Stage 3: Production Runtime
# ------------------------------------------------------------------------------
FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS runtime

LABEL org.opencontainers.image.title="Replacearr" \
      org.opencontainers.image.description="Unified Sonarr, Radarr, and Prowlarr replacement with RBAC and Go Plugin SDK" \
      org.opencontainers.image.source="https://github.com/replacearr/replacearr" \
      org.opencontainers.image.licenses="MIT"

RUN apk add --no-cache \
    ca-certificates \
    tzdata \
    su-exec \
    curl \
    ffmpeg && \
    mkdir -p \
      /config \
      /config/plugins \
      /config/definitions \
      /data/TV \
      /data/Movies \
      /data/Music \
      /data/Books \
      /data/Audiobooks \
      /data/downloads \
      /usr/local/share/replacearr/plugins \
      /usr/local/share/replacearr/definitions

COPY --from=go-builder /out/replacearr /usr/local/bin/replacearr
COPY --from=go-builder /out/plugins/ /usr/local/share/replacearr/plugins/
COPY definitions/ /usr/local/share/replacearr/definitions/
COPY docker/entrypoint.sh /entrypoint.sh

RUN chmod +x /usr/local/bin/replacearr /entrypoint.sh

ENV PUID=1000 \
    PGID=1000 \
    TZ=UTC \
    REPLACEARR_HOST=0.0.0.0 \
    REPLACEARR_PORT=8989 \
    REPLACEARR_CONFIG_DIR=/config \
    REPLACEARR_ENV=production

EXPOSE 8989

VOLUME ["/config", "/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -fsS http://localhost:8989/api/v1/system/health || exit 1

ENTRYPOINT ["/entrypoint.sh"]
