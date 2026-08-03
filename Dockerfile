# syntax=docker/dockerfile:1

# ---- build ------------------------------------------------------------------
# Pinned to the toolchain in go.mod. Bump both together.
FROM golang:1.25-alpine AS build

WORKDIR /src

# cotuongX has no third-party dependencies, but copying the module files first
# still gives Docker a stable cache layer if that ever changes.
COPY go.mod ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

ARG VERSION=docker
# CGO_ENABLED=0 produces a static binary, which is what lets the final stage be
# a scratch image with nothing to patch or exploit.
RUN CGO_ENABLED=0 GOOS=linux go build \
      -trimpath \
      -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/server ./cmd/server

# ---- runtime ----------------------------------------------------------------
FROM scratch

# The server itself makes no outbound TLS calls, but shipping the CA bundle
# keeps the image usable if a future release adds telemetry or a webhook.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/server /server
COPY web/static/ /web/static/

# Unprivileged. scratch has no /etc/passwd, so this is a raw uid:gid.
USER 65532:65532

ENV COTUONGX_ADDR=":8080" \
    COTUONGX_STATIC_DIR="/web/static" \
    COTUONGX_LOG_FORMAT="json"

EXPOSE 8080

# Uses the server's own /healthz rather than a shell, which scratch lacks.
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD ["/server", "-healthcheck"]

ENTRYPOINT ["/server"]
