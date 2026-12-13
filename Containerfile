# syntax=docker/dockerfile:1
FROM golang:1.25-alpine AS builder

ARG TARGETPLATFORM
ARG BUILDPLATFORM
ARG TARGETARCH
ARG TARGETVARIANT
ARG VERSION=dev

# Install base dependencies
RUN --mount=type=cache,target=/var/cache/apk,sharing=locked \
  apk add \
  pkgconf \
  git \
  ca-certificates

# Set build environment variables based on target platform
ENV CGO_ENABLED=0
ENV GOOS=linux
RUN case "${TARGETARCH}" in \
  "arm64") \
  echo "export GOARCH=arm64" >> /tmp/buildenv \
  ;; \
  *) \
  echo "export GOARCH=${TARGETARCH}" >> /tmp/buildenv \
  ;; \
  esac

WORKDIR /app

# Copy go mod files
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
  go mod download

# Copy source code
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build \
  . /tmp/buildenv && go build -a -ldflags "-X csible2mqtt/pkg/version.Version=${VERSION}" -o csible2mqtt ./cmd/csible2mqtt

# Production stage: distroless static (the binary is CGO-free) running as a
# non-root user. Includes ca-certificates and tzdata; no shell or package
# manager, so the container health check uses the binary's -healthcheck
# mode instead of a shell script.
FROM gcr.io/distroless/static-debian13:nonroot

# Enable healthcheck by default. /tmp is writable by the non-root user;
# the heartbeat file is touched on every device update and acquisition.
ENV HEALTHCHECK_FILE=/tmp/healthcheck

# Copy binary from builder stage (the BLE stack talks to BlueZ over D-Bus;
# mount the host system bus socket and adapter at run time)
COPY --from=builder --chmod=755 /app/csible2mqtt /usr/bin/csible2mqtt

# Use SIGTERM for graceful shutdown
STOPSIGNAL SIGTERM

# Health check: verify csible2mqtt is receiving messages
HEALTHCHECK --interval=60s --timeout=10s --start-period=30s --retries=3 \
  CMD ["/usr/bin/csible2mqtt", "-healthcheck"]

ENTRYPOINT ["/usr/bin/csible2mqtt"]
