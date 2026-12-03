# syntax=docker/dockerfile:1

ARG GO_VERSION=1.27.4
ARG ALPINE_VERSION=3.24.4

# ------------------------------------------------------------------------------
# Stage 1: 在构建机原生架构交叉编译（零 QEMU 模拟开销）
# ------------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine3.24 AS builder

ARG TARGETOS
ARG TARGETARCH
ARG SERVICE
ARG VERSION=dev

WORKDIR /src

RUN test -n "${SERVICE}" || (echo "build-arg SERVICE is required (e.g. identity, admin, audit, blog)" >&2 && exit 1)

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    go build -trimpath \
      -ldflags="-s -w -X main.Version=${VERSION} -X main.Name=${SERVICE}.service" \
      -o /out/bin/ "./app/${SERVICE}/service/cmd/..."

# ------------------------------------------------------------------------------
# Stage 2: 最小化非 root 运行镜像（兼顾 Compose healthcheck 与 k3s 探针）
# ------------------------------------------------------------------------------
FROM alpine:${ALPINE_VERSION} AS runtime

ARG SERVICE
ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-${SERVICE}-service" \
      org.opencontainers.image.source="https://github.com/Servora-Kit/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 plateau \
 && adduser -S -u 10001 -G plateau -H -s /sbin/nologin plateau \
 && mkdir -p /run/secrets \
 && chown 10001:10001 /run/secrets

WORKDIR /app

COPY --from=builder --chmod=0555 /out/bin/ /app/bin/
COPY --from=builder --chown=10001:10001 /src/app/${SERVICE}/service/configs/docker/ /app/configs/

USER 10001:10001

STOPSIGNAL SIGTERM

CMD ["/app/bin/server", "-conf", "/app/configs"]
