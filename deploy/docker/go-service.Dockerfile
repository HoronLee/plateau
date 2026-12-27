# syntax=docker/dockerfile:1

ARG GO_VERSION=1.27.5
ARG ALPINE_VERSION=3.25.0

# ------------------------------------------------------------------------------
# Stage 1: 在构建机原生架构交叉编译（零 QEMU 模拟开销）
# ------------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS builder

ARG TARGETOS
ARG TARGETARCH
ARG SERVICE
ARG VERSION=dev

ENV GOWORK=off
WORKDIR /src

RUN test -n "${SERVICE}" || (echo "build-arg SERVICE is required (e.g. identity, admin, audit)" >&2 && exit 1)

COPY go.mod go.sum ./
COPY api/gen/go ./api/gen/go
COPY infra ./infra
COPY security ./security
COPY transport ./transport
COPY app/${SERVICE}/service ./app/${SERVICE}/service

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    go build -mod=readonly -trimpath \
      -ldflags="-s -w -X main.Version=${VERSION} -X main.Name=${SERVICE}.service" \
      -o /out/bin/ "./app/${SERVICE}/service/cmd/..."

# ------------------------------------------------------------------------------
# Stage 2: 最小化非 root 运行镜像，预建挂载点以初始化空卷的权限
# ------------------------------------------------------------------------------
FROM alpine:${ALPINE_VERSION} AS runtime

ARG SERVICE
ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-${SERVICE}-service" \
      org.opencontainers.image.source="https://github.com/HoronLee/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 plateau \
 && adduser -S -u 10001 -G plateau -H -s /sbin/nologin plateau \
 && mkdir -p /run/secrets /run/openfga /app/logs \
 && chown 10001:10001 /run/secrets /run/openfga /app/logs

WORKDIR /app

COPY --from=builder --chmod=0555 /out/bin/ /app/bin/
COPY --from=builder --chown=10001:10001 /src/app/${SERVICE}/service/configs/ /app/configs/

USER 10001:10001

STOPSIGNAL SIGTERM

CMD ["/app/bin/server", "-conf", "/app/configs"]
