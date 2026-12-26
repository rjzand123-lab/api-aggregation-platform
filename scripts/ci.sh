#!/usr/bin/env bash
# Local checks only. Database and upstream tests require separate isolated fixtures.
set -euo pipefail
cd "$(dirname "$0")/.."
for f in run.sh scripts/*.sh scripts/acceptance/*.sh; do bash -n "$f"; done
bash scripts/check-arch-deps.sh
for check in check-docs-links check-api-urls check-window-modules; do node "scripts/$check.js"; done
go vet ./...
go test -count=1 -p 4 ./...
(cd sdk/go && go vet ./... && go test -count=1 ./...)
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./internal/... ./cmd/...
