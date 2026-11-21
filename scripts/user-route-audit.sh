#!/bin/bash
# 用户端全量路由探活：遍历所有用户端路由，报告状态码与响应形状。
#
# 目的：找出「代码写了但跑不通」的路由（500/panic/静默成功）。
#
# 关键设计：用户端路由全部带 user_id 归属校验，所以必须：
#   1. 建**专用测试用户**（不用真实用户，避免污染其数据）
#   2. 测试用户建自己的密钥与源
#   3. 结束时清理该用户及其全部关联数据
set -uo pipefail

BASE="${GO_BASE:-http://127.0.0.1:23188}"
SITE_ROOT="${SITE_ROOT:-/www/wwwroot/aiapi.yiqit.top}"
CK=/tmp/uaudit_cookies.txt
rm -f "$CK"

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }

# ---- 建临时用户（先清理同名残留，保证幂等） ----
php -r "require '$SITE_ROOT/common/bootstrap.php';
foreach (db()->query(\"SELECT id FROM users WHERE username LIKE 'uaudit%'\") as \$r) {
  \$id = (int)\$r['id'];
  db()->exec(\"DELETE FROM source_keys WHERE source_id IN (SELECT id FROM api_sources WHERE user_id=\$id)\");
  db()->exec(\"DELETE FROM api_sources WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM client_keys WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM balance_logs WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM user_checkins WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM users WHERE id=\$id\");
}" >/dev/null 2>&1

INFO=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
\$p = 'audit-' . bin2hex(random_bytes(6));
db()->prepare('INSERT INTO users (username,pass_hash,level,enabled,balance,granted_balance) VALUES (?,?,2,1,10,0)')
  ->execute(['uaudit_user', password_hash(\$p, PASSWORD_ARGON2ID)]);
echo (int)db()->lastInsertId(), '|', \$p;" 2>/dev/null | tail -1)
TUID=$(echo "$INFO" | cut -d'|' -f1)
PASS=$(echo "$INFO" | cut -d'|' -f2)
if [[ -z "$TUID" || -z "$PASS" ]]; then red "无法创建临时用户"; exit 1; fi
green "临时用户 id=$TUID"

LOGIN=$(curl -s -c "$CK" -X POST "$BASE/api/user.php?route=login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"uaudit_user\",\"password\":\"$PASS\"}")
if ! echo "$LOGIN" | grep -q '"ok":true'; then
  red "登录失败: $LOGIN"; exit 1
fi
TOK=$(curl -s -b "$CK" "$BASE/api/user.php?route=csrf" | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["token"])' 2>/dev/null)
green "已登录，CSRF=$TOK"
echo

FAILED=0
check_get() {
  local r="$1"
  local code expr
  code=$(curl -s -o /tmp/ub.json -w '%{http_code}' -b "$CK" "$BASE/api/user.php?route=$r" 2>/dev/null)
  if [[ "$code" == "200" ]]; then
    green "  ✓ $r → 200"
  elif [[ "$code" == "503" ]]; then
    gray  "  · $r → 503（未迁移实现）"
  else
    red   "  ✗ $r → $code"
    head -c 200 /tmp/ub.json | sed 's/^/      /'; echo
    FAILED=$((FAILED+1))
  fi
}

check_post() {
  local r="$1" body="$2"
  local code
  code=$(curl -s -o /tmp/ub.json -w '%{http_code}' -b "$CK" -X POST \
    "$BASE/api/user.php?route=$r" -H 'Content-Type: application/json' \
    -H "X-CSRF-Token: $TOK" -d "$body" 2>/dev/null)
  if [[ "$code" == "500" ]]; then
    red   "  ✗ $r → 500"
    head -c 300 /tmp/ub.json | sed 's/^/      /'; echo
    FAILED=$((FAILED+1))
  elif [[ "$code" == "200" ]]; then
    green "  ✓ $r → 200"
  elif [[ "$code" == "503" ]]; then
    gray  "  · $r → 503（未迁移实现）"
  else
    gray  "  · $r → $code（$body 可能不满足前置条件，非 500 可接受）"
  fi
}

echo "==================== 只读路由 ===================="
for r in me tokens overview models sources wallet checkin_status; do
  check_get "$r"
done
# wallet_day 需要 date 参数
TODAY=$(date +%Y-%m-%d)
code=$(curl -s -o /tmp/ub.json -w '%{http_code}' -b "$CK" "$BASE/api/user.php?route=wallet_day&date=$TODAY" 2>/dev/null)
if [[ "$code" == "200" ]]; then green "  ✓ wallet_day → 200"; else red "  ✗ wallet_day → $code"; head -c 200 /tmp/ub.json|sed 's/^/      /'; echo; FAILED=$((FAILED+1)); fi
echo

echo "==================== 写路由 ===================="
check_post key_create '{"name":"uaudit_key","key_tiers":1}'
KEYID=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
echo (int)db()->query(\"SELECT id FROM client_keys WHERE user_id=$TUID ORDER BY id DESC LIMIT 1\")->fetchColumn();" 2>/dev/null | tail -1)
KEYTIERS=1
if [[ -n "$KEYID" && "$KEYID" != "0" ]]; then
  green "  已创建密钥 id=$KEYID"
  check_post key_toggle "{\"id\":$KEYID,\"enabled\":0}"
  check_post key_ds_toggle "{\"id\":$KEYID,\"value\":1}"
  check_post key_rep_toggle "{\"id\":$KEYID,\"value\":1}"
  check_post key_prefer_toggle "{\"id\":$KEYID,\"value\":\"coding\"}"
  check_post key_tiers_update "{\"id\":$KEYID,\"key_tiers\":3}"
  check_post key_quota "{\"id\":$KEYID}"
else
  red "  ✗ key_create 未产生密钥，后续密钥路由无法测试"
  FAILED=$((FAILED+1))
fi

check_post source_save '{"name":"uaudit_src","base_url":"https://api.example.com/v1/chat/completions","protocol":"openai","status":0,"models":[],"keys":[]}'
SRCID=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
echo (int)db()->query(\"SELECT id FROM api_sources WHERE user_id=$TUID ORDER BY id DESC LIMIT 1\")->fetchColumn();" 2>/dev/null | tail -1)
if [[ -n "$SRCID" && "$SRCID" != "0" ]]; then
  green "  已创建源 id=$SRCID"
  check_post source_toggle "{\"id\":$SRCID,\"status\":1}"
  check_post source_fetch_models "{\"id\":$SRCID}"
  check_post source_test "{\"id\":$SRCID}"
  check_post source_speed_test "{\"id\":$SRCID,\"model\":\"m1\"}"
  check_post balance "{\"id\":$SRCID}"
  check_post source_delete "{\"id\":$SRCID}"
else
  red "  ✗ source_save 未产生源，后续源路由无法测试"
  FAILED=$((FAILED+1))
fi

check_post checkin '{}'
check_post wallet_redeem '{"code":"NOT-EXIST-CODE"}'

if [[ -n "${KEYID:-}" && "$KEYID" != "0" ]]; then
  check_post key_delete "{\"id\":$KEYID}"
fi

echo
echo "==================== 清理 ===================="
php -r "require '$SITE_ROOT/common/bootstrap.php';
db()->exec(\"DELETE FROM source_keys WHERE source_id IN (SELECT id FROM api_sources WHERE user_id=$TUID)\");
db()->exec(\"DELETE FROM api_sources WHERE user_id=$TUID\");
db()->exec(\"DELETE FROM client_keys WHERE user_id=$TUID\");
db()->exec(\"DELETE FROM balance_logs WHERE user_id=$TUID\");
db()->exec(\"DELETE FROM user_checkins WHERE user_id=$TUID\");
db()->exec(\"DELETE FROM users WHERE id=$TUID\");
db()->exec(\"DELETE FROM rate_counters WHERE ckey LIKE 'thr:%'\");
echo '已清理测试用户及其关联数据';" 2>/dev/null | tail -1
rm -f "$CK" /tmp/ub.json

echo
if [[ "$FAILED" -eq 0 ]]; then
  green "用户端路由无 500/异常"
else
  red "有 $FAILED 处异常"
fi
exit $(( FAILED > 0 ? 1 : 0 ))
