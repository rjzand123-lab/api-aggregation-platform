#!/bin/bash
# 管理端全量路由探活：遍历所有已实现路由，报告状态码。
#
# 目的：找出「代码写了但跑不通」的路由（500/panic）。
# 判据：只读路由应返回 200；写路由用最小合法载荷试探，不应 500。
# 会产生的副作用：写路由可能创建测试数据，脚本末尾统一清理。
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
CK=/tmp/audit_cookies.txt
rm -f "$CK"

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }

# ---- 建临时管理员并登录 ----
CRED="audit-$(python3 -c 'import secrets;print(secrets.token_hex(6))')"
m_sql "DELETE FROM admins WHERE username='audit_tmp'"
m_sql "INSERT INTO admins (username,pass_hash,enabled) VALUES ('audit_tmp','$(m_hash_password "$CRED")',1)"
if [[ -z "$CRED" ]]; then red "无法创建临时管理员"; exit 1; fi

LOGIN=$(curl -s -c "$CK" -X POST "$BASE/api/admin.php?route=login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"audit_tmp\",\"password\":\"$CRED\"}")
if ! echo "$LOGIN" | grep -q '"ok":true'; then
  red "登录失败: $LOGIN"; exit 1
fi
TOK=$(curl -s -b "$CK" "$BASE/api/admin.php?route=csrf" | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["token"])' 2>/dev/null)
green "已登录，CSRF=$TOK"
echo

# ---- 路由清单：GET 型（只读） ----
GET_ROUTES="dashboard users keys sources models logs balance_logs key_quotas price_list redeem_list
quality_settings payload_settings cdn_settings routing_settings naming_settings marketing_settings
session_settings register_status debug_status proxy_get proxy_nodes relay_sources relay_status
wb_protocols me source_health"

# ---- 路由清单：POST 型（写操作，用最小合法载荷） ----
# 格式：route|json_body
POST_ROUTES=(
  "user_create|{\"username\":\"audit_user\",\"password\":\"Audit1234\",\"level\":0}"
  "key_create|{\"name\":\"audit_key\",\"key_tiers\":1}"
  "price_save|{\"model\":\"audit-model\",\"input_price\":1,\"output_price\":2,\"cached_price\":0.1,\"enabled\":1}"
  "redeem_create|{\"amount\":1,\"count\":1,\"kind\":1}"
  "source_save|{\"name\":\"audit-source\",\"base_url\":\"https://api.example.com/v1/chat/completions\",\"protocol\":\"openai\",\"status\":0,\"models\":[],\"keys\":[]}"
  "model_save|{\"model_name\":\"audit-model\",\"is_free\":0,\"coding_ref\":50}"
  "register_set|{\"enabled\":0}"
  "session_set|{\"idle_timeout\":20}"
  "marketing_set|{\"checkin_enabled\":1}"
  "naming_set|{\"naming_mode\":\"family\"}"
  "routing_set|{\"failover_max_sources\":3}"
  "payload_set|{\"enabled\":0}"
  "cdn_set|{\"mode\":\"cloudflare\",\"trusted_cidrs\":\"\",\"ip_header\":\"x-forwarded-for\",\"trust_all\":0}"
  "quality_set|{\"context_guard_mode\":1}"
  "billing_switch|{\"billing_enforce\":1}"
  "qoder_pat_login|{\"pat\":\"bad\"}"
  "qoder_probe|{\"credential\":\"garbage\"}"
  "qwencode_device_start|{}"
  "qwencode_device_poll|{\"device_code\":\"AAAAAAAAAAAAAAAAAAAA\"}"
  "geminicli_probe|{\"credential\":\"notjson\"}"
  "geminicli_creds_check|{\"credential\":\"notjson\"}"
  "iflow_probe|{\"credential\":\"\"}"
  "wb_credits|{\"credential\":\"garbage\"}"
  "wb_checkin|{\"credential\":\"garbage\"}"
  "trae_probe|{\"credential\":\"garbage\"}"
  "trae_credits|{\"credential\":\"garbage\"}"
  "trae_checkin|{\"credential\":\"garbage\"}"
  "trae_rates|{\"credential\":\"garbage\"}"
)

echo "==================== 只读路由 ===================="
FAILED=0
for r in $GET_ROUTES; do
  url="$BASE/api/admin.php?route=$r"
  # source_health 需要 id：取任意一个源做只读探活；无源则跳过。
  if [[ "$r" == "source_health" ]]; then
    sid=$(m_query "SELECT id FROM api_sources ORDER BY id LIMIT 1")
    [[ -z "$sid" ]] && continue
    url="$url&id=$sid"
  fi
  code=$(curl -s -o /tmp/audit_body.json -w '%{http_code}' -b "$CK" "$url" 2>/dev/null)
  if [[ "$code" == "200" ]]; then
    green "  ✓ $r → 200"
  else
    red   "  ✗ $r → $code"
    head -c 200 /tmp/audit_body.json | sed 's/^/      /'
    echo
    FAILED=$((FAILED+1))
  fi
done

echo
echo "==================== 写路由 ===================="
for item in "${POST_ROUTES[@]}"; do
  r="${item%%|*}"
  body="${item#*|}"
  code=$(curl -s -o /tmp/audit_body.json -w '%{http_code}' -b "$CK" -X POST \
    "$BASE/api/admin.php?route=$r" -H 'Content-Type: application/json' \
    -H "X-CSRF-Token: $TOK" -d "$body" 2>/dev/null)
  if [[ "$code" == "500" ]]; then
    red   "  ✗ $r → 500"
    head -c 300 /tmp/audit_body.json | sed 's/^/      /'
    echo
    FAILED=$((FAILED+1))
  elif [[ "$code" == "200" ]]; then
    green "  ✓ $r → 200"
  else
    gray  "  · $r → $code（$body 可能不完整，非 500 可接受）"
  fi
done

echo
echo "==================== 清理 ===================="
m_sql "DELETE FROM client_keys WHERE name LIKE 'audit_%'"
m_sql "DELETE FROM api_sources WHERE name LIKE 'audit-%'"
m_sql "DELETE FROM users WHERE username LIKE 'audit_%'"
m_sql "DELETE FROM admins WHERE username = 'audit_tmp'"
m_sql "DELETE FROM price_rules WHERE model = 'audit-model'"
m_sql "DELETE FROM redeem_codes WHERE amount = 1 AND status = 0"
m_sql "DELETE FROM rate_counters WHERE ckey LIKE 'thr:%'"
echo "已清理测试数据"
rm -f "$CK" /tmp/audit_body.json

echo
if [[ "$FAILED" -eq 0 ]]; then
  green "全部路由无 500"
else
  red "有 $FAILED 条路由异常"
fi
exit $(( FAILED > 0 ? 1 : 0 ))
