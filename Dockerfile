# Stage 1: Build the embedded Vue 3 + TypeScript approval UI (arch-independent static assets)
FROM --platform=$BUILDPLATFORM node:22-alpine AS ui-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Cross-compile the static Go binary natively on BUILDPLATFORM
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=ui-builder /src/web/dist ./web/dist
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-s -w -X main.buildVersion=${VERSION} -X main.buildCommit=${COMMIT}" \
    -o /out/rollpin ./cmd/rollpin

# Stage 3: Export-only stage for extracting a static native Linux binary via BuildKit
# Usage: DOCKER_BUILDKIT=1 docker build --target binary --output type=local,dest=bin .
FROM scratch AS binary
COPY --from=go-builder /out/rollpin /rollpin

# Stage 4: Minimal runtime with Docker CLI, Compose plugin, and Git
FROM alpine:3.25
RUN apk add --no-cache ca-certificates docker-cli docker-cli-compose git tzdata
COPY --from=go-builder /out/rollpin /usr/local/bin/rollpin

EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --retries=3 --start-period=10s \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/rollpin"]
CMD ["serve", "--config", "/etc/rollpin/rollpin.yaml", "--listen", "0.0.0.0:8080"]
