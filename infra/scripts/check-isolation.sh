#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT_DIR"

VIOLATIONS=0

report_violation() {
  echo "[ISOLATION VIOLATION] $1" >&2
  VIOLATIONS=$((VIOLATIONS + 1))
}

check_pattern() {
  local target_dir="$1"
  local pattern="$2"
  local description="$3"

  if [[ ! -d "$target_dir" ]]; then
    return 0
  fi

  local matches
  matches="$(grep -rnE --exclude="AGENTS.md" --exclude-dir=".git" --exclude-dir="node_modules" --exclude-dir="_build" --exclude-dir="deps" --exclude-dir=".next" "$pattern" "$target_dir" || true)"
  if [[ -n "$matches" ]]; then
    report_violation "$description in $target_dir:"
    echo "$matches" >&2
  fi
}

# 1. core-go must not import or reference sibling services
check_pattern "services/core-go" "(services/(realtime-elixir|bot-fleet)|apps/web|bidpulse/bot-fleet)" "core-go references another service"

# 2. realtime-elixir must not use PostgreSQL drivers or reference sibling services
check_pattern "services/realtime-elixir" "(services/(core-go|bot-fleet)|apps/web|:ecto_sql|:postgrex|Postgrex)" "realtime-elixir breaches service or DB isolation"

# 3. bot-fleet must not import core-go or connect directly to PostgreSQL/Redis/gRPC
check_pattern "services/bot-fleet" "(services/(core-go|realtime-elixir)|apps/web|bidpulse/core-go|jackc/pgx|lib/pq|database/sql|redis/go-redis|gomodule/redigo|google\.golang\.org/grpc|contracts/gen/go|bidpulse/contracts)" "bot-fleet breaches public-API-only isolation"

# 4. apps/web must not import backend service internals or DB drivers
check_pattern "apps/web" "(services/(core-go|realtime-elixir|bot-fleet)|jackc/pgx|postgrex|(^|[^a-zA-Z0-9_])pg(['\"/]|$))" "apps/web breaches frontend/BFF isolation"

# 5. Prevent root go.mod / mix.exs / package.json that would collapse isolation
for forbidden_root_manifest in "go.mod" "go.work" "mix.exs" "package.json"; do
  if [[ -e "$ROOT_DIR/$forbidden_root_manifest" ]]; then
    report_violation "Root-level $forbidden_root_manifest found; manifests must live strictly inside each service directory"
  fi
done

if [[ "$VIOLATIONS" -gt 0 ]]; then
  echo "Isolation check failed with $VIOLATIONS violation(s)." >&2
  exit 1
fi

echo "Isolation check passed: all service boundaries are clean."
