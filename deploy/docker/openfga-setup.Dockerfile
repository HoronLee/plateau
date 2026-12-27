# syntax=docker/dockerfile:1

ARG ALPINE_VERSION=3.25.0
ARG OPENFGA_CLI_VERSION=v0.9

FROM openfga/cli:${OPENFGA_CLI_VERSION} AS fga-cli

FROM alpine:${ALPINE_VERSION} AS runtime

ARG VERSION=dev
ARG REVISION=unknown

LABEL org.opencontainers.image.title="plateau-openfga-setup" \
      org.opencontainers.image.source="https://github.com/HoronLee/plateau" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

RUN apk add --no-cache bash jq curl \
 && addgroup -S -g 10001 plateau \
 && adduser -S -u 10001 -G plateau -H -s /sbin/nologin plateau \
 && mkdir -p /run/openfga \
 && chown 10001:10001 /run/openfga

WORKDIR /app

COPY --from=fga-cli --chmod=0555 /fga /usr/local/bin/fga
COPY --chmod=0555 manifests/scripts/openfga/openfga.sh /app/openfga.sh
COPY --chmod=0555 deploy/docker/openfga-setup-entrypoint.sh /app/entrypoint.sh
COPY manifests/openfga /app/openfga

USER 10001:10001

ENTRYPOINT ["/app/entrypoint.sh"]
