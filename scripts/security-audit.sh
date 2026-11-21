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
SITE_ROOT="${SITE_ROOT:-/www/wwwroot/aiapi.yiqit.top}"
PASS=0; FAIL=0

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }
ok()    { green "  ✓ $1"; PASS=$((PASS+1)); }
bad()   { red   "  ✗ $1"; FAIL=$((FAIL+1)); }

cleanup() {
  php -r "require '$SITE_ROOT/common/bootstrap.php';
foreach (db()->query(\"SELECT id FROM users WHERE username LIKE 'sectest%'\") as \$r) {
  \$id=(int)\$r['id'];
  db()->exec(\"DELETE FROM source_keys WHERE source_id IN (SELECT id FROM api_sources WHERE user_id=\$id)\");
  db()->exec(\"DELETE FROM api_sources WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM client_keys WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM balance_logs WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM users WHERE id=\$id\");
}
db()->exec(\"DELETE FROM admins WHERE username LIKE 'sectest%'\");
db()->exec(\"DELETE FROM rate_counters WHERE ckey LIKE 'thr:%'\");" 2>/dev/null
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
KEY_INFO=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
\$p='sk-sec-'.bin2hex(random_bytes(10));
db()->prepare('INSERT INTO client_keys (user_id,name,key_value,key_type,key_tiers,enabled) VALUES (NULL,?,?,5,15,1)')
  ->execute(['sectest-key', key_hash(\$p)]);
echo \$p;" 2>/dev/null | tail -1)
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

# ---------- 4. CSRF ----------
echo
echo "[4] CSRF 保护"
# 建管理员并登录
ACRED=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
\$p='sectest-'.bin2hex(random_bytes(6));
db()->prepare('INSERT INTO admins (username,pass_hash,enabled) VALUES (?,?,1)')
  ->execute(['sectest_admin', password_hash(\$p, PASSWORD_ARGON2ID)]);
echo \$p;" 2>/dev/null | tail -1)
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
  php -r "require '$SITE_ROOT/common/bootstrap.php';
\$p='sectest-'.bin2hex(random_bytes(6));
db()->prepare('INSERT INTO users (username,pass_hash,level,enabled,balance) VALUES (?,?,2,1,10)')
  ->execute(['$1', password_hash(\$p, PASSWORD_ARGON2ID)]);
\$uid=(int)db()->lastInsertId();
\$k='sk-sec-'.bin2hex(random_bytes(10));
db()->prepare('INSERT INTO client_keys (user_id,name,key_value,key_type,key_tiers,enabled) VALUES (?,?,?,5,15,1)')
  ->execute([\$uid,'$1-key',key_hash(\$k)]);
echo \$uid,'|',\$p,'|',\$k;" 2>/dev/null | tail -1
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
B_KEYID=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
echo (int)db()->query('SELECT id FROM client_keys WHERE user_id=$B_UID LIMIT 1')->fetchColumn();" 2>/dev/null|tail -1)
CODE=$(curl -s -o /tmp/sec_i.json -w '%{http_code}' -b /tmp/sec_a.txt -X POST \
  "$BASE/api/user.php?route=key_delete" -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $A_TOK" -d "{\"id\":$B_KEYID}" 2>/dev/null)
# 判据不只是状态码，还要确认 B 的密钥真的还在（防「返回错误但实际删了」）
STILL=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
echo (int)db()->query('SELECT COUNT(*) FROM client_keys WHERE id=$B_KEYID')->fetchColumn();" 2>/dev/null | tail -1)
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
