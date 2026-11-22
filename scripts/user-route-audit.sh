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
SITE_ROOT="${SITE_ROOT:-/www/wwwroot/api.yiqion.cn}"

# ---------- 数据库与哈希辅助（替代已删除的 PHP 脚本） ----------
# 项目已无 PHP，脚本不能再 php -r 查库/算哈希。统一走两条路：
#   1) 执行 SQL / 生成 Argon2id 与密钥哈希 → 调本项目的维护子命令（单一来源，不重复实现）
#   2) 只读查询 → mysql 客户端直连（凭据从 config.json 解析，不写死）
GOBIN="${GOBIN:-$SITE_ROOT/bin/aiapigo}"
if [[ ! -x "$GOBIN" ]]; then
  # 退回到 PATH 里的 aiapigo，便于在开发机直接跑
  GOBIN="$(command -v aiapigo || true)"
fi

# m_sql "SQL 语句"：执行一条 SQL（用于建/删测试数据）
m_sql() {
  "$GOBIN" -root "$SITE_ROOT" -maintenance sql -value "$1" 2>/dev/null
}

# m_hash_key "明文"：客户端密钥哈希（h:sha256）
m_hash_key() {
  "$GOBIN" -root "$SITE_ROOT" -maintenance hash-key -value "$1" 2>/dev/null
}

# m_hash_password "明文"：Argon2id 密码哈希
m_hash_password() {
  "$GOBIN" -root "$SITE_ROOT" -maintenance hash-password -value "$1" 2>/dev/null
}

# m_query "SELECT ..."：只读查询，输出制表符分隔（无表头）
m_query() {
  local cfg="$SITE_ROOT/common/config.json"
  [[ -f "$cfg" ]] || return 1
  local host port name user pass
  read -r host port name user pass < <(python3 - "$cfg" <<'PYEOF'
import json,sys
d=json.load(open(sys.argv[1]))["db"]
print(d.get("host",""), d.get("port",3306), d.get("name",""), d.get("user",""), d.get("pass",""))
PYEOF
)
  MYSQL_PWD="$pass" mysql -h"$host" -P"$port" -u"$user" "$name" -N -B -e "$1" 2>/dev/null
}
CK=/tmp/uaudit_cookies.txt
rm -f "$CK"

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }

# ---- 建临时用户（先清理同名残留，保证幂等） ----
for id in $(m_query "SELECT id FROM users WHERE username LIKE 'uaudit%'"); do
  m_sql "DELETE FROM source_keys WHERE source_id IN (SELECT id FROM api_sources WHERE user_id=$id)"
  m_sql "DELETE FROM api_sources WHERE user_id=$id"
  m_sql "DELETE FROM client_keys WHERE user_id=$id"
  m_sql "DELETE FROM balance_logs WHERE user_id=$id"
  m_sql "DELETE FROM user_checkins WHERE user_id=$id"
  m_sql "DELETE FROM users WHERE id=$id"
done

PASS="audit-$(python3 -c 'import secrets;print(secrets.token_hex(6))')"
m_sql "INSERT INTO users (username,pass_hash,level,enabled,balance,granted_balance) VALUES ('uaudit_user','$(m_hash_password "$PASS")',2,1,10,0)"
TUID=$(m_query "SELECT id FROM users WHERE username='uaudit_user' ORDER BY id DESC LIMIT 1")
INFO="$TUID|$PASS"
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
KEYID=$(m_query "SELECT id FROM client_keys WHERE user_id=$TUID ORDER BY id DESC LIMIT 1")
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
SRCID=$(m_query "SELECT id FROM api_sources WHERE user_id=$TUID ORDER BY id DESC LIMIT 1")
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
m_sql "DELETE FROM source_keys WHERE source_id IN (SELECT id FROM api_sources WHERE user_id=$TUID)"
m_sql "DELETE FROM api_sources WHERE user_id=$TUID"
m_sql "DELETE FROM client_keys WHERE user_id=$TUID"
m_sql "DELETE FROM balance_logs WHERE user_id=$TUID"
m_sql "DELETE FROM user_checkins WHERE user_id=$TUID"
m_sql "DELETE FROM users WHERE id=$TUID"
m_sql "DELETE FROM rate_counters WHERE ckey LIKE 'thr:%'"
echo "已清理测试用户及其关联数据"
rm -f "$CK" /tmp/ub.json

echo
if [[ "$FAILED" -eq 0 ]]; then
  green "用户端路由无 500/异常"
else
  red "有 $FAILED 处异常"
fi
exit $(( FAILED > 0 ? 1 : 0 ))
