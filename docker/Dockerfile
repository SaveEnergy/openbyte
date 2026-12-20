# Build stage (base)
FROM golang:1.27.5-alpine AS builder-base

WORKDIR /app

# Build metadata
ARG VERSION=dev

# Install build dependencies
RUN apk add --no-cache git

# Copy go mod files first for caching
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Bundle the embedded browser entry points before compiling the server.
COPY scripts/build-web/ ./scripts/build-web/
COPY web/ ./web/
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    go run ./scripts/build-web

COPY cmd/ ./cmd/
COPY internal/ ./internal/

# Build openbyte binary
FROM builder-base AS builder-openbyte
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 GOOS=linux go build -overlay=bin/web/overlay.json -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /openbyte ./cmd/openbyte

# Server image
FROM alpine:3.25 AS server

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

# Copy openbyte binary (web assets are embedded)
COPY --from=builder-openbyte /openbyte /app/openbyte

# Create non-root user and data directory
RUN adduser -D -H -s /sbin/nologin openbyte && \
    mkdir -m 0700 /app/data && chown openbyte:openbyte /app/data
USER openbyte

VOLUME /app/data

# Expose API + Web UI port
EXPOSE 8080

# Canonical persistence path for the official container.
ENV DATA_DIR=/app/data

# Health check
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget -q --spider http://localhost:8080/health || exit 1

ENTRYPOINT ["/app/openbyte"]
