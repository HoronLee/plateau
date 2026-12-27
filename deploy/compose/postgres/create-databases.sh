#!/bin/sh
set -efu

: "${POSTGRES_SERVICE_DATABASES:=openfga,identity,admin}"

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

  # Production supplies a separate login for each database. Dev/CI use PGUSER.
  # Pass the variable name, never a credential, on the command line.
  credential_var=$(printf '%s_DB_PASSWORD' "$database" | tr '[:lower:]' '[:upper:]')
  psql -X \
    --set=credential_var="$credential_var" \
    --set=database_name="$database" \
    --set=ON_ERROR_STOP=1 \
    --dbname="${PGDATABASE:-postgres}" <<'SQL'
\getenv credential :credential_var
\if :{?credential}
SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', :'database_name', :'credential')
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = :'database_name')
\gexec
\set owner :database_name
\else
\set owner :USER
\endif

SELECT format('CREATE DATABASE %I OWNER %I', :'database_name', :'owner')
WHERE NOT EXISTS (
  SELECT 1 FROM pg_database WHERE datname = :'database_name'
)
\gexec
\if :{?credential}
REVOKE ALL ON DATABASE :"database_name" FROM PUBLIC;
\endif
SQL
done
