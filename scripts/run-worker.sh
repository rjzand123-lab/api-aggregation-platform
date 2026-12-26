#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export AIAPIGO_MODE=worker
exec ./run.sh
