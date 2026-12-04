# syntax=docker/dockerfile:1

ARG NODE_VERSION=26-alpine3.24
ARG PNPM_VERSION=12.25.1

# ------------------------------------------------------------------------------
# Stage 1: Node + Corepack + pnpm 基础层
# ------------------------------------------------------------------------------
FROM node:${NODE_VERSION} AS base

ARG PNPM_VERSION

ENV PNPM_HOME="/pnpm" \
    PATH="/pnpm:$PATH" \
    NEXT_TELEMETRY_DISABLED=1

RUN apk add --no-cache libc6-compat \
 && corepack enable \
 && corepack prepare "pnpm@${PNPM_VERSION}" --activate

# ------------------------------------------------------------------------------
# Stage 2: 仅按锁文件预取依赖，源码变更不破坏网络缓存
# ------------------------------------------------------------------------------
FROM base AS deps

ARG APP=identity
ARG PACKAGE=@plateau/identity-web

WORKDIR /workspace

COPY pnpm-lock.yaml pnpm-workspace.yaml ./

RUN --mount=type=cache,id=pnpm-root,target=/pnpm/store \
    pnpm fetch --frozen-lockfile --store-dir=/pnpm/store

COPY api/gen/package.json ./api/gen/package.json
COPY web/packages/plateau-utils/package.json ./web/packages/plateau-utils/package.json
COPY app/${APP}/web/package.json ./app/${APP}/web/package.json

RUN --mount=type=cache,id=pnpm-root,target=/pnpm/store \
    pnpm install --frozen-lockfile --offline --ignore-scripts --store-dir=/pnpm/store --filter "${PACKAGE}..."

# ------------------------------------------------------------------------------
# Stage 3: 构建共享包与 Next.js standalone 产物
# ------------------------------------------------------------------------------
FROM deps AS builder

ARG APP=identity
ARG PACKAGE=@plateau/identity-web
ARG IDENTITY_BACKEND_ORIGIN=http://identity-service:20000

ENV IDENTITY_BACKEND_ORIGIN="${IDENTITY_BACKEND_ORIGIN}"

COPY api/gen ./api/gen
COPY web/packages ./web/packages
COPY app/${APP}/web ./app/${APP}/web

RUN pnpm --filter "${PACKAGE}..." --if-present run build \
 && mkdir -p /out \
 && printf '#!/bin/sh\nexec node "/app/app/%s/web/server.js"\n' "${APP}" >/out/start.sh \
 && chmod 0555 /out/start.sh

# ------------------------------------------------------------------------------
# Stage 4: 最小化非 root Next.js standalone 运行镜像
# ------------------------------------------------------------------------------
FROM node:${NODE_VERSION} AS runner

ARG APP=identity
ARG PORT=20002
ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-${APP}-web" \
      org.opencontainers.image.source="https://github.com/Servora-Kit/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

RUN apk add --no-cache libc6-compat \
 && addgroup -S -g 10001 plateau \
 && adduser -S -u 10001 -G plateau -H -s /sbin/nologin plateau

WORKDIR /app

ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    HOSTNAME=0.0.0.0 \
    PORT="${PORT}"

COPY --from=builder --chown=10001:10001 /workspace/app/${APP}/web/.next/standalone ./
COPY --from=builder --chown=10001:10001 /workspace/app/${APP}/web/.next/static ./app/${APP}/web/.next/static
COPY --from=builder --chown=10001:10001 /workspace/app/${APP}/web/public ./app/${APP}/web/public
COPY --from=builder --chmod=0555 /out/start.sh /app/start.sh

USER 10001:10001

EXPOSE ${PORT}

STOPSIGNAL SIGTERM

CMD ["/app/start.sh"]
