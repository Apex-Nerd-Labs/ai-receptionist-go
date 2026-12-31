# syntax=docker/dockerfile:1
#
# Single Dockerfile for ai-receptionist-go, used by the release workflow
# (multi-arch buildx job) and by local builds:
#   docker build -t ai-receptionist-go .
#
# Build stage runs on the target platform so cgo compiles natively (buildx
# uses QEMU for the other architecture). Version info is passed as build args.

FROM golang:1.27-trixie AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
RUN apt-get update \
 && apt-get install -y --no-install-recommends gcc libc6-dev pkg-config libopus-dev libopusfile-dev libsoxr-dev \
 && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -trimpath \
      -ldflags "-s -w -X github.com/apex-nerd-labs/ai-receptionist-go/internal/version.Version=${VERSION} -X github.com/apex-nerd-labs/ai-receptionist-go/internal/version.Commit=${COMMIT} -X github.com/apex-nerd-labs/ai-receptionist-go/internal/version.Date=${DATE}" \
      -o /out/aireceptionist ./cmd/aireceptionist

FROM debian:trixie-slim
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates libopus0 libopusfile0 libsoxr0 \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 10001 aireceptionist \
 && useradd --uid 10001 --gid 10001 --no-create-home --home-dir /app --shell /usr/sbin/nologin aireceptionist \
 && mkdir -p /app/configs/businesses /app/messages /app/transcripts /app/recordings /app/intakes /app/runtime /app/secrets
COPY --from=build /out/aireceptionist /usr/local/bin/aireceptionist
COPY configs/businesses/ /app/configs/businesses/
COPY LICENSE NOTICE /app/
RUN rm -f /app/configs/businesses/examples.go && chown -R 10001:10001 /app && chmod 0700 /app/secrets
WORKDIR /app
USER 10001:10001
ENV HOME=/app
LABEL org.opencontainers.image.source="https://github.com/Apex-Nerd-Labs/ai-receptionist-go" \
      org.opencontainers.image.url="https://github.com/Apex-Nerd-Labs/ai-receptionist-go" \
      org.opencontainers.image.title="ai-receptionist-go" \
      org.opencontainers.image.description="AI phone receptionist (Go port of kirklandsig/AIReceptionist)" \
      org.opencontainers.image.licenses="AGPL-3.0-only" \
      org.opencontainers.image.vendor="APEX Nerd Labs" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${DATE}"
# Healthy while serve is registered with LiveKit: the worker refreshes
# runtime/aireceptionist.health every 10 s, and "aireceptionist health" fails
# when that file is missing or older than 45 s.
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["aireceptionist", "health"]
# Mount business YAML files at /app/configs/businesses, .env or aireceptionist.yaml at /app,
# and credentials at /app/secrets. Nothing secret is baked into the image.
ENTRYPOINT ["aireceptionist"]
CMD ["serve"]
