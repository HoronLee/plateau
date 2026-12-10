#!/bin/sh
set -eu

: "${POSTGRES_SERVICE_DATABASES:=openfga,identity,blog,resourcemanager,cloudrun}"

validate_identifier() {
  case "$1" in
  '' | *[!a-zA-Z0-9_]*)
    echo "invalid PostgreSQL identifier: $1" >&2
    exit 1
    ;;
  esac
}

for database in $(printf '%s' "$POSTGRES_SERVICE_DATABASES" | tr ',' ' '); do
  validate_identifier "$database"

  psql \
    --set=database_name="$database" \
    --set=ON_ERROR_STOP=1 \
    --dbname="${PGDATABASE:-postgres}" <<'SQL'
SELECT format('CREATE DATABASE %I', :'database_name')
WHERE NOT EXISTS (
  SELECT 1 FROM pg_database WHERE datname = :'database_name'
)
\gexec
SQL
done
