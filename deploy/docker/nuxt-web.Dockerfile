# syntax=docker/dockerfile:1

ARG NODE_VERSION=26-alpine3.24
ARG PNPM_VERSION=12.25.1

# ------------------------------------------------------------------------------
# Stage 1: Node + Corepack + pnpm 基础层
# ------------------------------------------------------------------------------
FROM node:${NODE_VERSION} AS base

ARG PNPM_VERSION

ENV PNPM_HOME="/pnpm" \
    PATH="/pnpm:$PATH"

RUN corepack enable \
 && corepack prepare "pnpm@${PNPM_VERSION}" --activate

# ------------------------------------------------------------------------------
# Stage 2: 仅按锁文件预取并离线安装目标应用及其共享依赖
# ------------------------------------------------------------------------------
FROM base AS deps

ARG APP=blog
ARG PACKAGE=@plateau/blog-web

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
# Stage 3: 构建共享包与 Nuxt Nitro 自包含产物 (.output)
# ------------------------------------------------------------------------------
FROM deps AS builder

ARG APP=blog
ARG PACKAGE=@plateau/blog-web

COPY api/gen ./api/gen
COPY web/packages ./web/packages
COPY app/${APP}/web ./app/${APP}/web

RUN pnpm --filter "${PACKAGE}..." --if-present run build

# ------------------------------------------------------------------------------
# Stage 4: 最小化非 root Nitro 运行镜像（无需 node_modules）
# ------------------------------------------------------------------------------
FROM node:${NODE_VERSION} AS runner

ARG APP=blog
ARG PORT=20992
ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-${APP}-web" \
      org.opencontainers.image.source="https://github.com/Servora-Kit/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

RUN addgroup -S -g 10001 plateau \
 && adduser -S -u 10001 -G plateau -H -s /sbin/nologin plateau

WORKDIR /app

ENV NODE_ENV=production \
    NITRO_HOST=0.0.0.0 \
    NITRO_PORT="${PORT}"

COPY --from=builder --chown=10001:10001 /workspace/app/${APP}/web/.output ./.output

USER 10001:10001

EXPOSE ${PORT}

STOPSIGNAL SIGTERM

CMD ["node", ".output/server/index.mjs"]
