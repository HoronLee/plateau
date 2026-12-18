# syntax=docker/dockerfile:1

ARG GO_VERSION=1.27.4
ARG ALPINE_VERSION=3.25.0

# ------------------------------------------------------------------------------
# Stage 1: 在构建机原生架构交叉编译（CGO_ENABLED=0）
# ------------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine3.24 AS builder

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY controller/ ./controller/

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    go build -trimpath \
      -ldflags="-s -w -X main.Version=${VERSION}" \
      -o /out/bin/manager ./controller/cmd

# ------------------------------------------------------------------------------
# Stage 2: 最小化非 root 控制器运行镜像
# ------------------------------------------------------------------------------
FROM alpine:${ALPINE_VERSION} AS runtime

ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-controller-manager" \
      org.opencontainers.image.source="https://github.com/HoronLee/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 plateau \
 && adduser -S -u 10001 -G plateau -H -s /sbin/nologin plateau

WORKDIR /app

COPY --from=builder --chmod=0555 /out/bin/manager /app/bin/manager

USER 10001:10001

STOPSIGNAL SIGTERM

ENTRYPOINT ["/app/bin/manager"]
