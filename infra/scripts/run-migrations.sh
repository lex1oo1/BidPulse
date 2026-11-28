#!/bin/sh
set -eu
export LC_ALL=C

: "${BIDPULSE_APP_DB_PASSWORD:?BIDPULSE_APP_DB_PASSWORD must be set}"

# Prefer discrete PG* env vars so credentials never appear in process arguments.
# If PGHOST is not set, fall back to parsing DATABASE_URL into PG* env vars.
if [ -z "${PGHOST:-}" ]; then
  : "${DATABASE_URL:?PGHOST or DATABASE_URL must be set}"
  uri="${DATABASE_URL#postgres://}"
  uri="${uri#postgresql://}"
  creds_and_rest="${uri%%@*}"
  host_and_rest="${uri#*@}"
  case "$creds_and_rest" in
    *:*)
      export PGUSER="${creds_and_rest%%:*}"
      export PGPASSWORD="${creds_and_rest#*:}"
      ;;
    *)
      export PGUSER="$creds_and_rest"
      ;;
  esac
  host_port="${host_and_rest%%/*}"
  db_and_query="${host_and_rest#*/}"
  case "$host_port" in
    *:*)
      export PGHOST="${host_port%%:*}"
      export PGPORT="${host_port#*:}"
      ;;
    *)
      export PGHOST="$host_port"
      export PGPORT="${PGPORT:-5432}"
      ;;
  esac
  export PGDATABASE="${db_and_query%%\?*}"
  case "$db_and_query" in
    *\?*)
      query="${db_and_query#*\?}"
      old_ifs="$IFS"
      IFS='&'
      # shellcheck disable=SC2086
      set -- $query
      IFS="$old_ifs"
      for param in "$@"; do
        case "$param" in
          sslmode=*)
            export PGSSLMODE="${param#sslmode=}"
            ;;
        esac
      done
      ;;
  esac
  unset DATABASE_URL
fi

: "${PGHOST:?PGHOST must be set}"
: "${PGUSER:?PGUSER must be set}"
: "${PGDATABASE:?PGDATABASE must be set}"
: "${PGPASSWORD:?PGPASSWORD must be set}"

MIGRATIONS_DIR="${MIGRATIONS_DIR:-/migrations}"

psql -v ON_ERROR_STOP=1 <<'SQL'
CREATE TABLE IF NOT EXISTS schema_migrations (
  version TEXT PRIMARY KEY,
  applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
SQL

found=0
for file in "$MIGRATIONS_DIR"/*.up.sql; do
  [ -e "$file" ] || continue
  found=1
  version="$(basename "$file" .up.sql)"
  if ! printf '%s\n' "$version" | grep -Eq '^[0-9]{6}_[a-z0-9_]+$'; then
    echo "Invalid migration filename: $file" >&2
    exit 1
  fi

  applied="$(psql -v ON_ERROR_STOP=1 -v version="$version" -tA <<'SQL' | tr -d '[:space:]'
SELECT 1 FROM schema_migrations WHERE version = :'version';
SQL
)"
  if [ "$applied" = "1" ]; then
    echo "Skipping already applied migration: $version"
    continue
  fi

  echo "Applying migration: $version"
  psql -v ON_ERROR_STOP=1 -f "$file"
  psql -v ON_ERROR_STOP=1 -v version="$version" <<'SQL'
INSERT INTO schema_migrations (version) VALUES (:'version') ON CONFLICT DO NOTHING;
SQL
done

if [ "$found" -eq 0 ]; then
  echo "No migration files found in $MIGRATIONS_DIR" >&2
  exit 1
fi

# Read runtime role password via psql \getenv so it never appears in process argv.
psql -v ON_ERROR_STOP=1 <<'SQL'
\getenv app_pw BIDPULSE_APP_DB_PASSWORD
ALTER ROLE bidpulse_app WITH LOGIN PASSWORD :'app_pw';
SQL

echo "All migrations applied cleanly."
