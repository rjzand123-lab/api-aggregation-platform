#!/usr/bin/env bash
set -euo pipefail
# Expects three local binaries compiled as described in docs/plugins/README.md.
export PLUGIN_ADDR=127.0.0.1:24560
PLUGIN_SECRET=$(head -c 32 /dev/urandom | base64)
export PLUGIN_SECRET
for name in notifier-webhook exporter-jsonl; do
  "./$name" &
  pid=$!
  trap 'kill -TERM "$pid" 2>/dev/null || true' EXIT
  for i in {1..30}; do
    if curl -fs "http://$PLUGIN_ADDR/.well-known/aiapigo-plugin.json" >/dev/null; then break; fi
    sleep 0.2
  done
  kill -0 "$pid"
  ./check
  kill -TERM "$pid"
  wait "$pid"
  trap - EXIT
done
