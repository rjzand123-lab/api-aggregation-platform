#!/usr/bin/env bash
# Run only against an empty disposable database, after compiling the Linux app.test binary.
set -euo pipefail
[[ ${MYSQL_DB:-} == kill_worker_test ]] || { echo 'requires MYSQL_DB=kill_worker_test' >&2; exit 2; }
testbin=${1:-./app.test}
tmp=$(mktemp -d)
export WORKER_CLAIM_FILE="$tmp/claimed"
trap 'rm -f "$WORKER_CLAIM_FILE"; rmdir "$tmp"' EXIT
CRASH=1 "$testbin" -test.run '^TestLinuxLeaseCrash$' -test.v &
child=$!
for ((n=0;n<150;n++)); do
  if [[ -s $WORKER_CLAIM_FILE ]]; then break; fi
  kill -0 "$child" || exit 1
  sleep 0.1
done
if [[ ! -s $WORKER_CLAIM_FILE ]]; then
  kill -TERM "$child" || true
  wait "$child" || true
  exit 1
fi
kill -KILL "$child"
rc=0
wait "$child" || rc=$?
[[ $rc == 137 ]]
CRASH=0 "$testbin" -test.v -test.run '^TestLinuxLeaseCrash$' -test.timeout 100s
