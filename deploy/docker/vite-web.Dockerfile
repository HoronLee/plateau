# syntax=docker/dockerfile:1

ARG NODE_VERSION=26-alpine3.24
ARG PNPM_VERSION=12.25.1
ARG NGINX_UNPRIVILEGED_VERSION=1.31-alpine

# ------------------------------------------------------------------------------
# Stage 1: Node + pnpm 基础层
# ------------------------------------------------------------------------------
FROM node:${NODE_VERSION} AS base

ARG PNPM_VERSION

ENV PNPM_HOME="/pnpm" \
    PATH="/pnpm:$PATH"

RUN apk add --no-cache libc6-compat \
 && npm install -g "pnpm@${PNPM_VERSION}"

# ------------------------------------------------------------------------------
# Stage 2: 仅按锁文件预取依赖，源码变更不破坏网络缓存
# ------------------------------------------------------------------------------
FROM base AS deps

ARG APP=console
ARG PACKAGE=@plateau/console-web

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
# Stage 3: 构建共享契约包与 Vite SPA 生产静态产物
# ------------------------------------------------------------------------------
FROM deps AS builder

ARG APP=console
ARG PACKAGE=@plateau/console-web
ARG VITE_ACCOUNT_CENTER_URL=""

ENV VITE_ACCOUNT_CENTER_URL="${VITE_ACCOUNT_CENTER_URL}"

COPY api/gen ./api/gen
COPY web/packages ./web/packages
COPY app/${APP}/web ./app/${APP}/web

RUN pnpm --filter "${PACKAGE}..." --if-present run build

# ------------------------------------------------------------------------------
# Stage 4: 非特权 Nginx 静态托管（UID 101，监听 8080，零 Node.js 运行时）
# ------------------------------------------------------------------------------
FROM nginx/nginx-unprivileged:${NGINX_UNPRIVILEGED_VERSION} AS runner

ARG APP=console
ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-${APP}-web" \
      org.opencontainers.image.source="https://github.com/Servora-Kit/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

COPY --chmod=0444 deploy/docker/spa.nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=builder --chown=101:101 /workspace/app/${APP}/web/dist /usr/share/nginx/html

EXPOSE 8080

STOPSIGNAL SIGQUIT

CMD ["nginx", "-g", "daemon off;"]
