#!/usr/bin/env bash
set -Eeuo pipefail

api_url="${FGA_API_URL:-http://openfga:8080}"
store_name="${FGA_STORE_NAME:-plateau}"
model_file="${OPENFGA_MODEL:-/app/openfga/fga.mod}"
tuples_file="${OPENFGA_TUPLES:-/app/openfga/tuples/platform-services.yaml}"
env_file="${OPENFGA_ENV_FILE:-/tmp/openfga.env}"
wait_timeout="${OPENFGA_WAIT_TIMEOUT:-60}"

health_url="${api_url%/}/healthz"
deadline=$((SECONDS + wait_timeout))
until curl -fsS "$health_url" >/dev/null 2>&1; do
  if ((SECONDS >= deadline)); then
    echo "openfga-setup: timed out after ${wait_timeout}s waiting for ${health_url}" >&2
    exit 1
  fi
  sleep 1
done

/app/openfga.sh init \
  --api-url "$api_url" \
  --store-name "$store_name" \
  --model "$model_file" \
  --env-file "$env_file"

/app/openfga.sh sync-tuples \
  --api-url "$api_url" \
  --tuples-file "$tuples_file" \
  --env-file "$env_file"
