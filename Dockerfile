# syntax=docker/dockerfile:1

# --- Build stage ---
# Uses a pinned Go 1.26 image (no "latest") for reproducible builds.
# BUILDPLATFORM keeps the builder on the host arch while cross-compiling
# to the target arch via TARGETOS/TARGETARCH, enabling multi-arch builds.
FROM --platform=$BUILDPLATFORM golang:1.26 AS builder

WORKDIR /src

COPY go.mod ./
COPY . .

ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/microgrid-dispatch ./cmd/server

# Create a writable data directory owned by the non-root runtime user.
RUN mkdir -p /out/data && chown -R 65532:65532 /out/data

# --- Runtime stage ---
# scratch keeps the final image minimal: only the binary, config and an
# empty data directory. No shell, no package manager, no build toolchain.
FROM scratch

COPY --from=builder /out/microgrid-dispatch /microgrid-dispatch
COPY --from=builder /src/config.json /config.json
COPY --from=builder --chown=65532:65532 /out/data /var/lib/microgrid

ENV MG_CONFIG_FILE=/config.json
ENV MG_DATA_FILE=/var/lib/microgrid/state.json

USER 65532:65532
EXPOSE 47711
ENTRYPOINT ["/microgrid-dispatch"]
