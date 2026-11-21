#!/bin/bash
# 管理端全量路由探活：遍历所有已实现路由，报告状态码。
#
# 目的：找出「代码写了但跑不通」的路由（500/panic）。
# 判据：只读路由应返回 200；写路由用最小合法载荷试探，不应 500。
# 会产生的副作用：写路由可能创建测试数据，脚本末尾统一清理。
set -uo pipefail

BASE="${GO_BASE:-http://127.0.0.1:23188}"
SITE_ROOT="${SITE_ROOT:-/www/wwwroot/aiapi.yiqit.top}"
CK=/tmp/audit_cookies.txt
rm -f "$CK"

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }

# ---- 建临时管理员并登录 ----
CRED=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
\$p = 'audit-' . bin2hex(random_bytes(6));
db()->prepare('INSERT INTO admins (username,pass_hash,enabled) VALUES (?,?,1)')
  ->execute(['audit_tmp', password_hash(\$p, PASSWORD_ARGON2ID)]);
echo \$p;" 2>/dev/null | tail -1)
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
wb_protocols me"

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
  code=$(curl -s -o /tmp/audit_body.json -w '%{http_code}' -b "$CK" "$BASE/api/admin.php?route=$r" 2>/dev/null)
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
php -r "require '$SITE_ROOT/common/bootstrap.php';
db()->exec(\"DELETE FROM client_keys WHERE name LIKE 'audit_%'\");
db()->exec(\"DELETE FROM api_sources WHERE name LIKE 'audit-%'\");
db()->exec(\"DELETE FROM users WHERE username LIKE 'audit_%'\");
db()->exec(\"DELETE FROM admins WHERE username = 'audit_tmp'\");
db()->exec(\"DELETE FROM price_rules WHERE model = 'audit-model'\");
db()->exec(\"DELETE FROM redeem_codes WHERE amount = 1 AND status = 0\");
db()->exec(\"DELETE FROM rate_counters WHERE ckey LIKE 'thr:%'\");
echo '已清理测试数据';" 2>/dev/null | tail -1
rm -f "$CK" /tmp/audit_body.json

echo
if [[ "$FAILED" -eq 0 ]]; then
  green "全部路由无 500"
else
  red "有 $FAILED 条路由异常"
fi
exit $(( FAILED > 0 ? 1 : 0 ))
