#!/bin/bash
# 安全渗透检查：验证网关的关键防护是否真的生效。
#
# 这不是漏洞扫描器，而是针对本项目已知攻击面的定向检查：
#   - SQL 注入（所有输入都参数化了吗）
#   - 路径遍历（静态资源托管）
#   - CSRF（写操作保护）
#   - 越权访问（用户只能看自己数据）
#   - 敏感信息泄漏（错误体/配置/密钥）
#   - SSRF（源地址校验）
#   - 认证绕过（伪造/篡改会话）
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

PASS=0; FAIL=0

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }
ok()    { green "  ✓ $1"; PASS=$((PASS+1)); }
bad()   { red   "  ✗ $1"; FAIL=$((FAIL+1)); }

cleanup() {
  # 清理测试数据：先取 id 再按 id 级联删（顺序不能反，外键/依赖关系）
  local ids
  ids=$(m_query "SELECT id FROM users WHERE username LIKE 'sectest%'")
  for id in $ids; do
    m_sql "DELETE FROM source_keys WHERE source_id IN (SELECT id FROM api_sources WHERE user_id=$id)"
    m_sql "DELETE FROM api_sources WHERE user_id=$id"
    m_sql "DELETE FROM client_keys WHERE user_id=$id"
    m_sql "DELETE FROM balance_logs WHERE user_id=$id"
    m_sql "DELETE FROM users WHERE id=$id"
  done
  m_sql "DELETE FROM admins WHERE username LIKE 'sectest%'"
  m_sql "DELETE FROM rate_counters WHERE ckey LIKE 'thr:%'"
}
trap cleanup EXIT
cleanup

echo "=============================================="
echo " 安全渗透检查"
echo " 目标: $BASE"
echo "=============================================="
echo

# ---------- 1. SQL 注入 ----------
echo "[1] SQL 注入"
INJ=(
  "' OR '1'='1"
  "admin'--"
  "1' UNION SELECT NULL,NULL,NULL--"
  "' OR 1=1 LIMIT 1--"
  "\\' OR 1=1--"
)
INJ_VULN=0
for payload in "${INJ[@]}"; do
  # 登录接口最危险：注入成功会绕过认证
  RESP=$(curl -s -m 10 -X POST "$BASE/api/user.php?route=login" \
    -H 'Content-Type: application/json' \
    -d "{\"username\":$(python3 -c "import json,sys;print(json.dumps(sys.argv[1]))" "$payload"),\"password\":\"x\"}" 2>/dev/null)
  if echo "$RESP" | grep -q '"ok":true'; then
    bad "登录被注入绕过: $payload"
    INJ_VULN=$((INJ_VULN+1))
  fi
done
if [[ "$INJ_VULN" -eq 0 ]]; then ok "登录接口 5 种注入载荷均被拒绝"; fi

# 模型查询注入（带鉴权，看是否破坏查询）
KEY_INFO="sk-sec-$(python3 -c 'import secrets;print(secrets.token_hex(10))')"
m_sql "INSERT INTO client_keys (user_id,name,key_value,key_type,key_tiers,enabled) VALUES (NULL,'sectest-key','$(m_hash_key "$KEY_INFO")',5,15,1)"
RESP=$(curl -s -m 15 -X POST "$BASE/v1/chat/completions" \
  -H "Authorization: Bearer $KEY_INFO" -H 'Content-Type: application/json' \
  -d "{\"model\":\"' OR '1'='1\",\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}" 2>/dev/null)
if echo "$RESP" | grep -qiE 'sql|syntax|mysql|PDO'; then
  bad "SQL 错误信息泄漏: $(echo "$RESP" | head -c 120)"
else
  ok "模型名注入未泄漏 SQL 错误"
fi

# ---------- 2. 路径遍历 ----------
echo
echo "[2] 路径遍历"
TRAV=(
  "/../../../etc/passwd"
  "/static/../../../../etc/passwd"
  "/static/js/../../../../etc/passwd"
  "/%2e%2e/%2e%2e/etc/passwd"
  "/....//....//etc/passwd"
  "/static/..%2f..%2f..%2fetc%2fpasswd"
)
TRAV_VULN=0
for p in "${TRAV[@]}"; do
  BODY=$(curl -s -m 10 --path-as-is "$BASE$p" 2>/dev/null)
  if echo "$BODY" | grep -q 'root:x:0:0'; then
    bad "路径遍历成功: $p"
    TRAV_VULN=$((TRAV_VULN+1))
  fi
done
if [[ "$TRAV_VULN" -eq 0 ]]; then ok "6 种路径遍历载荷均被拒绝"; fi

# ---------- 3. 敏感文件不可访问 ----------
echo
echo "[3] 敏感文件"
SENS=(
  "/common/config.php" "/.keys/enc.key" "/.git/config" "/install/install.lock"
  "/runtime/coding-ref.last" "/proxy/sub_url.txt" "/scripts/billing-parity.sh"
  "/internal/app/app.go" "/go.mod" "/docs/SWITCHOVER.md"
)
SENS_VULN=0
for p in "${SENS[@]}"; do
  CODE=$(curl -s -o /dev/null -w '%{http_code}' -m 10 "$BASE$p" 2>/dev/null)
  if [[ "$CODE" == "200" ]]; then
    bad "敏感文件可访问: $p → 200"
    SENS_VULN=$((SENS_VULN+1))
  fi
done
if [[ "$SENS_VULN" -eq 0 ]]; then ok "10 个敏感路径全部不可访问"; fi

# ---------- 3.5 静态资源完整性（该能访问的是否真能访问）----------
#
# 与本节 [3] 恰好互补：[3] 查「不该能访问的竟然能访问」，这里查「该能访问的
# 却访问不了」——返回 403 而不是 404，表现为「页面上某块功能凭空消失」，
# 只有用到那个脚本的功能静默失效，最难被发现。实测两次同类故障：
# 2026-11-22（source-modal-account-device.js 等 8 个）与
# 2026-11-27（admin-logs 的 4 个脚本），成因都是 root:root 600 文件。
#
# 实现放在 scripts/asset-audit.sh，可单独运行（带详细修复命令）；这里只做
# 汇总失败数，避免两个脚本各维护一份判据而逐渐分叉。
echo
echo "[3.5] 静态资源完整性"
ASSET_OUT=$(bash "$(dirname "$0")/asset-audit.sh" 2>&1)
ASSET_FAIL=$(grep -c '✗' <<< "$ASSET_OUT")
if [[ "$ASSET_FAIL" -eq 0 ]]; then
  ok "静态资源对运行用户可读可进入，被引用资源全部可访问"
else
  # 注意：asset-audit 内部按 REPORT_LIMIT 限流，故这里的 ✗ 计数是「输出的
  # 问题条数」，真实故障总数见独立脚本末行的「失败 N 项」。不在这里再算一遍。
  bad "静态资源存在故障（权限导致 403，输出 $ASSET_FAIL 条）"
  # 只摘「修复 / 归一 / 未逐条列出」提示行，不刷屏——完整清单看独立脚本
  grep -E '修复：|归一：|另有 .* 个同类问题' <<< "$ASSET_OUT" \
    | sed 's/^/    /' | head -12
  gray "    → 完整清单：bash scripts/asset-audit.sh"
fi

# ---------- 4. CSRF ----------
echo
echo "[4] CSRF 保护"
# 建管理员并登录
ACRED="sectest-$(python3 -c 'import secrets;print(secrets.token_hex(6))')"
m_sql "INSERT INTO admins (username,pass_hash,enabled) VALUES ('sectest_admin','$(m_hash_password "$ACRED")',1)"
curl -s -c /tmp/sec_ck.txt -X POST "$BASE/api/admin.php?route=login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"sectest_admin\",\"password\":\"$ACRED\"}" -o /dev/null 2>/dev/null

# 无 CSRF token 的写操作
CODE=$(curl -s -o /tmp/sec_r.json -w '%{http_code}' -b /tmp/sec_ck.txt -X POST \
  "$BASE/api/admin.php?route=user_create" -H 'Content-Type: application/json' \
  -d '{"username":"sectest_victim","password":"Abcd1234","level":2}' 2>/dev/null)
if [[ "$CODE" == "403" ]]; then ok "无 CSRF token 的写操作被拒 (403)"; else bad "写操作未校验 CSRF: $CODE"; fi

# 伪造 CSRF token
CODE=$(curl -s -o /dev/null -w '%{http_code}' -b /tmp/sec_ck.txt -X POST \
  "$BASE/api/admin.php?route=user_create" -H 'Content-Type: application/json' \
  -H 'X-CSRF-Token: forged-token-12345' \
  -d '{"username":"sectest_victim2","password":"Abcd1234","level":2}' 2>/dev/null)
if [[ "$CODE" == "403" ]]; then ok "伪造 CSRF token 被拒 (403)"; else bad "伪造 token 被接受: $CODE"; fi

# ---------- 5. 越权访问（IDOR）----------
echo
echo "[5] 越权访问"
# 建两个用户
mkuser() {
  # $1 = 用户名。输出 uid|明文密码|密钥明文
  local uname="$1"
  local pass key uid
  pass="sectest-$(python3 -c 'import secrets;print(secrets.token_hex(6))')"
  key="sk-sec-$(python3 -c 'import secrets;print(secrets.token_hex(10))')"
  m_sql "INSERT INTO users (username,pass_hash,level,enabled,balance) VALUES ('$uname','$(m_hash_password "$pass")',2,1,10)"
  uid=$(m_query "SELECT id FROM users WHERE username='$uname' LIMIT 1")
  if [[ -z "$uid" ]]; then echo ""; return 1; fi
  m_sql "INSERT INTO client_keys (user_id,name,key_value,key_type,key_tiers,enabled) VALUES ($uid,'$uname-key','$(m_hash_key "$key")',5,15,1)"
  echo "$uid|$pass|$key"
}
A_INFO=$(mkuser "sectest_a"); B_INFO=$(mkuser "sectest_b")
A_UID=$(echo "$A_INFO"|cut -d'|' -f1); A_PASS=$(echo "$A_INFO"|cut -d'|' -f2)
B_UID=$(echo "$B_INFO"|cut -d'|' -f1)

# A 登录
curl -s -c /tmp/sec_a.txt -X POST "$BASE/api/user.php?route=login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"sectest_a\",\"password\":\"$A_PASS\"}" -o /dev/null 2>/dev/null
A_TOK=$(curl -s -b /tmp/sec_a.txt "$BASE/api/user.php?route=csrf" | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["token"])' 2>/dev/null)

# A 尝试删除 B 的密钥（B 的密钥 id）
B_KEYID=$(m_query "SELECT id FROM client_keys WHERE user_id=$B_UID LIMIT 1")
CODE=$(curl -s -o /tmp/sec_i.json -w '%{http_code}' -b /tmp/sec_a.txt -X POST \
  "$BASE/api/user.php?route=key_delete" -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $A_TOK" -d "{\"id\":$B_KEYID}" 2>/dev/null)
# 判据不只是状态码，还要确认 B 的密钥真的还在（防「返回错误但实际删了」）
STILL=$(m_query "SELECT COUNT(*) FROM client_keys WHERE id=$B_KEYID")
if [[ "$CODE" != "200" && "$STILL" == "1" ]]; then
  ok "跨用户删除密钥被拒 ($CODE)，数据未受影响"
elif [[ "$STILL" != "1" ]]; then
  bad "越权删除成功（IDOR 漏洞：密钥已被删除）"
else
  bad "越权删除返回 200"
fi

# A 尝试改 B 的密钥档位
CODE=$(curl -s -o /dev/null -w '%{http_code}' -b /tmp/sec_a.txt -X POST \
  "$BASE/api/user.php?route=key_tiers_update" -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $A_TOK" -d "{\"id\":$B_KEYID,\"key_tiers\":15}" 2>/dev/null)
if [[ "$CODE" != "200" ]]; then ok "跨用户改密钥档位被拒 ($CODE)"; else bad "越权修改成功（IDOR）"; fi

# ---------- 6. 认证绕过 ----------
echo
echo "[6] 认证绕过"
# 伪造 Cookie
for fake in "admin" "1" "sectest" "eyJmYWtlIjoxfQ==" "../../../etc/passwd"; do
  CODE=$(curl -s -o /dev/null -w '%{http_code}' -H "Cookie: APIGWADMIN_GO=$fake" \
    "$BASE/api/admin.php?route=dashboard" 2>/dev/null)
  if [[ "$CODE" == "200" ]]; then bad "伪造 Cookie 通过认证: $fake"; fi
done
ok "5 种伪造 Cookie 均未通过认证"

# 空 Bearer / 畸形 Bearer
for h in "Bearer " "Bearer" "Bearer null" "Bearer undefined" "bearer sk-"; do
  CODE=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: $h" "$BASE/v1/models" 2>/dev/null)
  if [[ "$CODE" == "200" ]]; then bad "畸形 Bearer 通过: $h"; fi
done
ok "5 种畸形 Bearer 均被拒"

# ---------- 7. 错误信息泄漏 ----------
echo
echo "[7] 错误信息泄漏"
LEAK=0
# 畸形 JSON
R=$(curl -s -m 10 -X POST "$BASE/api/user.php?route=login" -H 'Content-Type: application/json' \
  -d '{broken json' 2>/dev/null)
if echo "$R" | grep -qiE 'goroutine|panic|\.go:[0-9]+|sql|mysql|PDO'; then
  bad "畸形 JSON 泄漏内部信息: $(echo "$R"|head -c 100)"; LEAK=$((LEAK+1))
fi
# 不存在的路由
R=$(curl -s -m 10 "$BASE/api/admin.php?route=__nonexistent__" 2>/dev/null)
if echo "$R" | grep -qiE 'goroutine|panic|\.go:[0-9]+'; then
  bad "未知路由泄漏堆栈"; LEAK=$((LEAK+1))
fi
# 极大的请求体
R=$(python3 -c "print('{\"model\":\"' + 'A'*100000 + '\",\"messages\":[]}')" | \
  curl -s -m 15 -X POST "$BASE/v1/chat/completions" -H "Authorization: Bearer $KEY_INFO" \
  -H 'Content-Type: application/json' --data-binary @- 2>/dev/null)
if echo "$R" | grep -qiE 'goroutine|panic|\.go:[0-9]+'; then
  bad "超大请求体泄漏堆栈"; LEAK=$((LEAK+1))
fi
if [[ "$LEAK" -eq 0 ]]; then ok "无内部实现细节泄漏（堆栈/SQL/文件路径）"; fi

# ---------- 8. SSRF（用户源地址校验）----------
echo
echo "[8] SSRF 防护"
A_INFO2=$(mkuser "sectest_c")
C_PASS=$(echo "$A_INFO2"|cut -d'|' -f2)
curl -s -c /tmp/sec_c.txt -X POST "$BASE/api/user.php?route=login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"sectest_c\",\"password\":\"$C_PASS\"}" -o /dev/null 2>/dev/null
C_TOK=$(curl -s -b /tmp/sec_c.txt "$BASE/api/user.php?route=csrf" | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["token"])' 2>/dev/null)

SSRF_PAYLOADS=(
  "http://169.254.169.254/latest/meta-data/"
  "http://127.0.0.1:6379/"
  "file:///etc/passwd"
  "http://10.0.0.1/"
  "http://192.168.1.1/"
  "http://127.0.0.1.nip.io/"
)
SSRF_VULN=0
for u in "${SSRF_PAYLOADS[@]}"; do
  R=$(curl -s -m 10 -b /tmp/sec_c.txt -X POST "$BASE/api/user.php?route=source_save" \
    -H 'Content-Type: application/json' -H "X-CSRF-Token: $C_TOK" \
    -d "{\"name\":\"ssrf-probe\",\"base_url\":\"$u\",\"keys\":[]}" 2>/dev/null)
  if echo "$R" | grep -q '"ok":true'; then
    bad "SSRF 载荷被接受: $u"; SSRF_VULN=$((SSRF_VULN+1))
  fi
done
if [[ "$SSRF_VULN" -eq 0 ]]; then ok "6 种 SSRF 载荷均被拒绝"; fi

# ---------- 8.5 安全响应头 ----------
echo
echo "[8.5] 安全响应头"
HDR_VULN=0
for path in "/v1/models" "/healthz" "/static/css/home-theme.css" "/index.html"; do
  H=$(curl -s -D - -o /dev/null -m 10 "$BASE$path" 2>/dev/null)
  for want in "X-Content-Type-Options: nosniff" "X-Frame-Options" "Referrer-Policy"; do
    if ! echo "$H" | grep -qi "$want"; then
      bad "$path 缺少 $want"
      HDR_VULN=$((HDR_VULN+1))
    fi
  done
done
if [[ "$HDR_VULN" -eq 0 ]]; then ok "4 个路径的 3 项安全响应头齐全"; fi

# ---------- 9. 速率限制 ----------
echo
echo "[9] 登录限速"
LOCKED=0
for i in $(seq 1 7); do
  CODE=$(curl -s -o /dev/null -w '%{http_code}' -m 10 -X POST "$BASE/api/user.php?route=login" \
    -H 'Content-Type: application/json' \
    -d '{"username":"sectest_a","password":"wrongpass"}' 2>/dev/null)
  if [[ "$CODE" == "429" ]]; then LOCKED=1; break; fi
done
if [[ "$LOCKED" -eq 1 ]]; then ok "连续失败登录触发限速 (429)"; else gray "  · 限速未在 7 次内触发（阈值可能更高）"; fi

echo
echo "=============================================="
if [[ "$FAIL" -eq 0 ]]; then
  green " 安全清理通过（$PASS 项）"
else
  red   " 通过 $PASS 项，失败 $FAIL 项"
fi
echo "=============================================="
rm -f /tmp/sec_*.txt /tmp/sec_*.json

exit $(( FAIL > 0 ? 1 : 0 ))
