#!/usr/bin/env bash
set -euo pipefail
umask 077
: "${SITE_ROOT:?}" "${KEY_BACKUP_DIR:?}"
[[ $KEY_BACKUP_DIR = /* ]]
mkdir -p "$KEY_BACKUP_DIR"
dest=$(mktemp -d "$KEY_BACKUP_DIR/private-XXXXXX")
cd "$SITE_ROOT"
config=common/config.json
[[ -r $config ]] || config=common/config.php
tar -czf "$dest/site.tar.gz" "$config" .keys/enc.key
(cd "$dest"; sha256sum site.tar.gz >SHA256SUMS)
echo "$dest"
