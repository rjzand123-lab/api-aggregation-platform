#!/usr/bin/env bash
# Copy a CLOSED binlog from the DBA's server-side archive. Never truncate source logs.
set -euo pipefail
umask 077
: "${BINLOG_DIR:?}"
file=${1:?closed binlog}
name=$(basename "$file")
[[ $name =~ ^[a-zA-Z0-9_.-]+\.[0-9]+$ && $BINLOG_DIR = /* && -f $file ]]
mkdir -p "$BINLOG_DIR"
[[ ! -e $BINLOG_DIR/$name ]]
cp "$file" "$BINLOG_DIR/$name"
cmp "$file" "$BINLOG_DIR/$name"
(cd "$BINLOG_DIR"; sha256sum "$name" > "$name.sha256")
