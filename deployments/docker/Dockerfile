# syntax=docker/dockerfile:1

# --- build ---------------------------------------------------------------------
FROM golang:1.27-alpine AS build

WORKDIR /src

# Build deps cache.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

ARG VERSION=dev
ENV CGO_ENABLED=0

RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/reflow ./cmd/reflow && \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/reflow-api ./cmd/reflow-api && \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/reflow-worker ./cmd/reflow-worker

# --- runtime --------------------------------------------------------------------
FROM alpine:3.20 AS runtime

# Non-root; read-only-friendly. CA certs for TLS to PostgreSQL / secret managers.
# Numeric UID: kubelet cannot verify runAsNonRoot against a named image user.
RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -S -g 10001 reflow && \
    adduser -S -u 10001 -G reflow -h /home/reflow reflow

COPY --from=build /out/reflow /out/reflow-api /out/reflow-worker /usr/local/bin/

USER 10001:10001
WORKDIR /home/reflow

ENV REFLOW_LOG_FORMAT=json REFLOW_LOG_LEVEL=info

EXPOSE 8080

# Default to the API; override with `command:` (Compose) or `command:` (K8s):
#   command: ["/usr/local/bin/reflow-worker"]
#   command: ["/usr/local/bin/reflow", ...]
# NOTE: do not use ENTRYPOINT here — Compose appends `command` as arguments
# to the entrypoint, which would silently run the API in worker containers.
CMD ["/usr/local/bin/reflow-api"]
