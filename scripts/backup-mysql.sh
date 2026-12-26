#!/usr/bin/env bash
# MYSQL_CNF must point to a private client option file. No passwords on argv.
set -euo pipefail
umask 077
: "${MYSQL_CNF:?}" "${MYSQL_DB:?}" "${BACKUP_DIR:?}"
[[ $MYSQL_CNF = /* && $MYSQL_DB =~ ^[A-Za-z0-9_]+$ && $BACKUP_DIR = /* ]]
mkdir -p "$BACKUP_DIR"
dest=$(mktemp -d "$BACKUP_DIR/aiapigo-$(date -u +%Y%m%dT%H%M%SZ)-XXXXXX")
dump=$(command -v mariadb-dump || command -v mysqldump)
opts=(--defaults-extra-file="$MYSQL_CNF" --single-transaction --quick --skip-lock-tables --skip-add-drop-table --hex-blob)
if [[ ${BINLOG:-0} = 1 ]]; then opts+=(--master-data=2); fi
"$dump" "${opts[@]}" "$MYSQL_DB" | gzip -c >"$dest/full.sql.gz"
(cd "$dest"; gzip -t full.sql.gz; sha256sum full.sql.gz > SHA256SUMS)
# List retention candidates for reviewed removal. Never delete the last usable copy.
find "$BACKUP_DIR" -mindepth 1 -maxdepth 1 -name 'aiapigo-*' -type d -mtime "+${KEEP_DAYS:-14}" -print >&2
echo "$dest"
