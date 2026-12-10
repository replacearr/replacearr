# ==============================================================================
# Replacearr — Root Development Dockerfile
# Go + Node image for local containerized development (docker-compose.yml).
# Production image: docker/Dockerfile
# ==============================================================================
FROM golang:1.27-alpine@sha256:cf2fc05a29c7c40e7e14c6528ed5ca016d2b82daa1104c8004d9679589c7ed4d

# Pin Air for reproducible live-reload builds (dev-only; not in production).
ARG AIR_VERSION=v1.67.4

# Dev image uses Alpine-packaged nodejs/npm (unpinned). Host and CI use Node 24 (.nvmrc);
# production UI builds use node:24-alpine in docker/Dockerfile.
RUN apk add --no-cache \
    nodejs \
    npm \
    git \
    bash \
    curl \
    make \
    ca-certificates \
    tzdata \
    ffmpeg \
    procps
# procps provides a fuller pkill; BusyBox fuser (from Alpine) still frees :REPLACEARR_PORT.

# Install Air into the image PATH (/go/bin is already on PATH in the official Go image).
RUN go install "github.com/air-verse/air@${AIR_VERSION}"

WORKDIR /workspace

# Cache Go module dependencies
COPY go.mod go.sum ./
RUN go mod download

# Cache frontend npm dependencies when present
COPY web/package*.json ./web/
RUN cd web && npm ci

# Pinned gitleaks for the pre-commit hook (.githooks/pre-commit). Dev image only.
COPY scripts/install-gitleaks.sh /tmp/install-gitleaks.sh
RUN /tmp/install-gitleaks.sh && rm /tmp/install-gitleaks.sh

# Copy remaining project files (overlaid by bind mount in docker-compose.yml)
COPY . .

# Pre-build sample plugins and static frontend so a cold image can serve immediately
RUN make build-web build-plugins

ENV REPLACEARR_HOST=0.0.0.0 \
    REPLACEARR_PORT=8989 \
    REPLACEARR_CONFIG_DIR=/config \
    REPLACEARR_ENV=development

EXPOSE 8989 5173

HEALTHCHECK --interval=15s --timeout=5s --start-period=90s --retries=8 \
    CMD curl -fsS http://localhost:8989/api/v1/system/health || exit 1

CMD ["./entrypoint.sh"]
