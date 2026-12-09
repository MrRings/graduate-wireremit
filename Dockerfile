# =============================================================================
# Dockerfile for the Wiremit transfers API
#
# A multi-stage build: the first stage has the full Go toolchain (about
# 300 MB) and compiles the program. The second stage copies only the finished
# binary into a small Alpine image, so the image we run is a few MB and has no
# compiler or source code in it.
# =============================================================================

# ---- Stage 1: build ---------------------------------------------------------
FROM golang:1.25-alpine AS build

WORKDIR /src

# Copy only the dependency files first and download the modules. Docker caches
# each step, so as long as go.mod and go.sum do not change, this slow step is
# reused on the next build even when our code changes.
COPY go.mod go.sum ./
RUN go mod download

# Now copy the rest of the source and compile it.
COPY . .

# CGO_ENABLED=0 builds a fully static binary that needs no C libraries, so it
# runs on any Linux image. -trimpath removes local file paths from the binary,
# and -ldflags="-s -w" strips debug symbols to make it smaller.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

# ---- Stage 2: run -----------------------------------------------------------
FROM alpine:3.22

# Run as an ordinary user, not root, so a bug in the service cannot change
# the rest of the container.
RUN adduser -D -H -u 10001 appuser
USER appuser

COPY --from=build /out/api /usr/local/bin/api

# Documents the port the API listens on (set by the PORT variable).
EXPOSE 8080

# Docker marks the container unhealthy if /health stops answering. Alpine's
# built-in wget is enough for this, so no extra tools are installed.
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null "http://localhost:${PORT:-8080}/health" || exit 1

ENTRYPOINT ["/usr/local/bin/api"]
