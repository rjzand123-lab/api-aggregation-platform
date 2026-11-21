#!/usr/bin/env bash
# replay 对拍准备脚本：创建临时测试密钥，供 Go 与 PHP 两端共用。
#
# 为什么需要一个共用密钥：replay 的本质是「同一份凭据、同一份请求，
# 分别打到 Go 与 PHP 实现，比对响应」。两端读同一个 client_keys 行，
# 才能排除凭据差异带来的噪声。
#
# 用法：bash scripts/replay-prepare.sh
# 清理：bash scripts/replay-prepare.sh --clean
set -euo pipefail

ROOT="${SITE_ROOT:-/www/wwwroot/aiapi.yiqit.top}"
KEYFILE="/tmp/replay_key.txt"

run_php() {
  php -r "require '${ROOT}/common/bootstrap.php'; $1" 2>/dev/null | tail -1
}

if [[ "${1:-}" == "--clean" ]]; then
  run_php "db()->prepare('DELETE FROM client_keys WHERE name = ?')->execute(['replay-temp']); echo 'cleaned';"
  rm -f "$KEYFILE"
  echo "已清理 replay 测试密钥"
  exit 0
fi

# 幂等：先清理同名旧密钥
run_php "db()->prepare('DELETE FROM client_keys WHERE name = ?')->execute(['replay-temp']); echo 'ok';" >/dev/null

PLAIN=$(run_php "
\$p = 'sk-replay-' . bin2hex(random_bytes(16));
\$st = db()->prepare('INSERT INTO client_keys (user_id,name,key_value,key_type,key_tiers,enabled,ds_opt,rep_detect,daily_limit,prefer) VALUES (NULL,?,?,5,15,1,0,0,0,\"chat\")');
\$st->execute(['replay-temp', key_hash(\$p)]);
echo \$p;
")

if [[ -z "$PLAIN" ]]; then
  echo "ERROR: 创建测试密钥失败" >&2
  exit 1
fi

printf '%s' "$PLAIN" > "$KEYFILE"
chmod 600 "$KEYFILE"
echo "测试密钥已写入 $KEYFILE"
echo "现在可运行：GO_PHP_REPLAY=1 go test ./internal/replay -v"
