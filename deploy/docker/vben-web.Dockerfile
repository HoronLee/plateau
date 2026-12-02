# syntax=docker/dockerfile:1

ARG NODE_VERSION=26-alpine3.24
ARG PNPM_VERSION=12.25.1
ARG NGINX_UNPRIVILEGED_VERSION=1.31-alpine

# ------------------------------------------------------------------------------
# Stage 1: 构建根仓共享契约包 (@plateau/api, @servora/plateau-utils)
# ------------------------------------------------------------------------------
FROM node:${NODE_VERSION} AS root-shared

ARG PNPM_VERSION

ENV PNPM_HOME="/pnpm" \
    PATH="/pnpm:$PATH"

RUN corepack enable \
 && corepack prepare "pnpm@${PNPM_VERSION}" --activate

WORKDIR /workspace

COPY pnpm-lock.yaml pnpm-workspace.yaml ./

RUN --mount=type=cache,id=pnpm-root,target=/pnpm/store \
    pnpm fetch --frozen-lockfile --store-dir=/pnpm/store

COPY api/gen/package.json ./api/gen/package.json
COPY web/packages/plateau-utils/package.json ./web/packages/plateau-utils/package.json

RUN --mount=type=cache,id=pnpm-root,target=/pnpm/store \
    pnpm install --frozen-lockfile --offline --ignore-scripts --store-dir=/pnpm/store \
      --filter @plateau/api --filter @servora/plateau-utils

COPY api/gen ./api/gen
COPY web/packages/plateau-utils ./web/packages/plateau-utils

RUN pnpm --filter @servora/plateau-utils run build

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
# Stage 3: 非特权 Nginx 静态托管（UID 101，监听 8080，零 Node.js 运行时）
# ------------------------------------------------------------------------------
FROM nginx/nginx-unprivileged:${NGINX_UNPRIVILEGED_VERSION} AS runner

ARG APP=admin
ARG VBEN_APP_DIR=apps/web-antd
ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-${APP}-web" \
      org.opencontainers.image.source="https://github.com/Servora-Kit/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

COPY --chmod=0444 deploy/docker/spa.nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=builder --chown=101:101 /workspace/app/${APP}/web/${VBEN_APP_DIR}/dist /usr/share/nginx/html

EXPOSE 8080

STOPSIGNAL SIGQUIT

CMD ["nginx", "-g", "daemon off;"]
