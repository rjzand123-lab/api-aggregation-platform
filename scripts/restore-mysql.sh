#!/usr/bin/env bash
set -euo pipefail
: "${MYSQL_CNF:?}" "${RESTORE_DB:?}"
[[ $RESTORE_DB =~ ^[A-Za-z0-9_]+_restore$ && $MYSQL_CNF = /* ]] || exit 2
bash "$(dirname "$0")/verify-backup.sh" "${1:?backup directory}"
client=$(command -v mariadb || command -v mysql)
db=("$client" --defaults-extra-file="$MYSQL_CNF" --batch -N "$RESTORE_DB")
[[ $("${db[@]}" -e 'SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()') == 0 ]] || { echo 'target must be an empty *_restore database' >&2; exit 3; }
gzip -dc "$1/full.sql.gz" | "${db[@]}"
"${db[@]}" -e 'SELECT COUNT(*) AS table_count FROM information_schema.tables WHERE table_schema=DATABASE(); SELECT COUNT(*) AS jobs FROM worker_jobs'
