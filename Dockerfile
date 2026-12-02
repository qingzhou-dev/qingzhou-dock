# Stage 1: Build Vue 3 frontend
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web/ ./
RUN npm run build

# Stage 2: Build Go backend with embedded frontend assets
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH
ENV GOTOOLCHAIN=auto
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=web-builder /src/web/dist ./web/dist

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/qingzhou-dock ./cmd/server

# Stage 3: Minimal runtime image with ffmpeg/ffprobe
FROM alpine:3.21

RUN apk add --no-cache ffmpeg ca-certificates tzdata \
    && mkdir -p /data

WORKDIR /app
COPY --from=go-builder /out/qingzhou-dock /usr/local/bin/qingzhou-dock

ENV QINGZHOU_HOST=0.0.0.0 \
    QINGZHOU_PORT=8090 \
    QINGZHOU_DISCOVERY_PORT=8091 \
    QINGZHOU_DATA_DIR=/data \
    TZ=Asia/Shanghai

VOLUME ["/data"]
EXPOSE 8090 8091/udp

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${QINGZHOU_PORT}/api/v1/health" >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/qingzhou-dock"]
