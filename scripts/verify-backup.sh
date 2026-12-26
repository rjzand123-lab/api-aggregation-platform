#!/usr/bin/env bash
set -euo pipefail
cd -- "${1:?backup directory}"
[[ $(wc -l <SHA256SUMS) -eq 1 ]]
grep -Eq '^[0-9a-f]{64}  full\.sql\.gz$' SHA256SUMS
sha256sum -c SHA256SUMS
gzip -t full.sql.gz
