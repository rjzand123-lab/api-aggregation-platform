#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
bash scripts/check-modules.sh
deps=$(go list -deps ./internal/ext)
if grep -E '^aiapigo/internal/(app|httpsrv|install|mydb|redisclient)(/|$)' <<<"$deps"; then
  echo 'extensions must remain independent of the site and storage clients' >&2
  exit 1
fi
