# syntax=docker/dockerfile:1

ARG NODE_VERSION=26-alpine
ARG PNPM_VERSION=12.25.1
ARG CADDY_VERSION=2.11-alpine

# ------------------------------------------------------------------------------
# Stage 1: 构建根仓共享契约包 (@plateau/api, @horonlee/plateau-utils)
# ------------------------------------------------------------------------------
FROM node:${NODE_VERSION} AS root-shared

ARG PNPM_VERSION

ENV PNPM_HOME="/pnpm" \
    PATH="/pnpm:$PATH"

RUN npm install -g "pnpm@${PNPM_VERSION}"

WORKDIR /workspace

COPY pnpm-lock.yaml pnpm-workspace.yaml ./

COPY api/gen/package.json ./api/gen/package.json
COPY web/packages/plateau-utils/package.json ./web/packages/plateau-utils/package.json

RUN --mount=type=cache,id=pnpm-root,target=/pnpm/store \
    pnpm install --frozen-lockfile --ignore-scripts --store-dir=/pnpm/store \
      --filter @plateau/api --filter @horonlee/plateau-utils

COPY api/gen ./api/gen
COPY web/packages/plateau-utils ./web/packages/plateau-utils

RUN pnpm --filter @horonlee/plateau-utils run build

# ------------------------------------------------------------------------------
# Stage 2: 构建独立的 Vue Vben Admin workspace 静态产物
# ------------------------------------------------------------------------------
FROM root-shared AS builder

ARG APP=admin
ARG VBEN_BUILD_SCRIPT=build

COPY app/${APP}/web ./app/${APP}/web

WORKDIR /workspace/app/${APP}/web

RUN --mount=type=cache,id=pnpm-vben,target=/pnpm/store-vben \
    npm_config_yes=true COREPACK_ENABLE_DOWNLOAD_PROMPT=0 \
    pnpm install --frozen-lockfile --store-dir=/pnpm/store-vben \
 && NODE_OPTIONS=--max-old-space-size=8192 pnpm run "${VBEN_BUILD_SCRIPT}"

# ------------------------------------------------------------------------------
# Stage 3: 官方 Caddy 同时提供 HTTPS 反向代理和 Vben 静态资源
# ------------------------------------------------------------------------------
FROM caddy:${CADDY_VERSION} AS runner

ARG APP=admin
ARG VBEN_APP_DIR=apps/web-antd
ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-${APP}-web" \
      org.opencontainers.image.source="https://github.com/HoronLee/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

COPY deploy/compose/caddy/Caddyfile.prod /etc/caddy/Caddyfile
COPY deploy/compose/caddy/routes.caddy /etc/caddy/routes.caddy
COPY --from=builder /workspace/app/${APP}/web/${VBEN_APP_DIR}/dist /srv
