#!/usr/bin/env bash
set -euo pipefail

: "${DATABASE_URL:?DATABASE_URL must be set}"
: "${BIDPULSE_APP_DB_PASSWORD:?BIDPULSE_APP_DB_PASSWORD must be set}"

MIGRATIONS_DIR="${MIGRATIONS_DIR:-/migrations}"

psql "$DATABASE_URL" -v ON_ERROR_STOP=1 <<'SQL'
CREATE TABLE IF NOT EXISTS schema_migrations (
  version TEXT PRIMARY KEY,
  applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
SQL

for file in $(ls -1 "$MIGRATIONS_DIR"/*.up.sql | sort); do
  version="$(basename "$file" .up.sql)"
  applied="$(psql "$DATABASE_URL" -tAc "SELECT 1 FROM schema_migrations WHERE version = '${version}'" | tr -d '[:space:]')"
  if [[ "$applied" == "1" ]]; then
    echo "Skipping already applied migration: $version"
    continue
  fi
  echo "Applying migration: $version"
  psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f "$file"
  psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -c "INSERT INTO schema_migrations (version) VALUES ('${version}') ON CONFLICT DO NOTHING;"
done

# Configure login capability & password for the least-privilege runtime role via psql variable binding
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -v app_pw="$BIDPULSE_APP_DB_PASSWORD" <<'SQL'
ALTER ROLE bidpulse_app WITH LOGIN PASSWORD :'app_pw';
SQL

echo "All migrations applied cleanly."
