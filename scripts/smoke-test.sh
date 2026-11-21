#!/usr/bin/env bash
# 切换后冒烟测试：验证 Go 服务的关键链路是否正常。
#
# 用法：
#   bash scripts/smoke-test.sh                    # 测本地 Go 服务
#   GO_BASE=http://127.0.0.1:23188 bash scripts/smoke-test.sh
#   GO_BASE=https://aiapi.yiqit.top bash scripts/smoke-test.sh   # 测切换后的公网入口
#
# 设计原则：只读为主（不写业务数据），失败即明确报出哪一步、为什么。
set -uo pipefail

GO_BASE="${GO_BASE:-http://127.0.0.1:23188}"
SITE_ROOT="${SITE_ROOT:-/www/wwwroot/aiapi.yiqit.top}"
PASS=0
FAIL=0

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }

ok()   { green "  ✓ $1"; PASS=$((PASS+1)); }
bad()  { red   "  ✗ $1"; FAIL=$((FAIL+1)); }
note() { gray  "    $1"; }

code_of() { curl -s -o /dev/null -w '%{http_code}' -m 15 "$@" 2>/dev/null; }
body_of() { curl -s -m 30 "$@" 2>/dev/null; }

echo "=============================================="
echo " Go 网关切换冒烟测试"
echo " 目标: $GO_BASE"
echo " 站点根: $SITE_ROOT"
echo "=============================================="
echo

# ---------- 1. 健康检查 ----------
echo "[1/6] 健康检查"
H=$(body_of "$GO_BASE/healthz")
if echo "$H" | grep -q '"ok":true'; then
  ok "healthz 正常 ($H)"
else
  bad "healthz 异常: ${H:0:200}"
  note "服务没起来？检查 systemctl status aiapigo / 端口占用"
fi

# ---------- 2. 敏感路径必须 404 ----------
echo
echo "[2/6] 敏感路径收口"
for p in /common/config.php /.keys/enc.key /install/index.php /runtime/coding-ref.last /scripts/replay-prepare.sh; do
  c=$(code_of "$GO_BASE$p")
  if [[ "$c" == "404" ]]; then
    ok "$p → 404"
  else
    bad "$p → $c（必须 404，否则配置/密钥泄露）"
  fi
done

# ---------- 3. 静态资源可访问 ----------
echo
echo "[3/6] 静态资源"
# 注意：/index.html 会被 Go 的 FileServer 301 到 /（标准行为，跟随后仍是 200）。
# 因此这里跟随重定向看最终结果——判据是「最终能拿到 200」，不是「第一次就 200」。
for p in /index.html /static/js/sidebar.js /static/css/home-theme.css /user/login.html /yqapi/login.html; do
  c=$(curl -sL -o /dev/null -w '%{http_code}' -m 15 "$GO_BASE$p" 2>/dev/null)
  if [[ "$c" == "200" ]]; then
    ok "$p → 200"
  else
    bad "$p → $c"
    note "方案 A 需要为 static/user/yqapi/index.html 建软链接；方案 B 由 nginx 直出"
  fi
done

# ---------- 4. 鉴权必须 401 ----------
echo
echo "[4/6] 鉴权收口"
c=$(code_of "$GO_BASE/v1/models")
if [[ "$c" == "401" ]]; then
  ok "无密钥访问 /v1/models → 401"
else
  bad "无密钥访问 /v1/models → $c（应为 401）"
fi
B=$(body_of "$GO_BASE/v1/models")
if echo "$B" | grep -q 'invalid_api_key'; then
  ok "错误类型为 invalid_api_key"
else
  bad "错误体不符预期: ${B:0:150}"
fi

c=$(code_of "$GO_BASE/v1/chat/completions" -X POST -H 'Content-Type: application/json' -d '{}')
if [[ "$c" == "401" ]]; then
  ok "无密钥 POST /v1/chat/completions → 401"
else
  bad "无密钥 POST → $c（应为 401）"
fi

# ---------- 5. 带真实密钥的端到端 ----------
echo
echo "[5/6] 端到端（需要真实密钥）"
KEYFILE="/tmp/smoke_key.txt"
if [[ -f "$KEYFILE" ]]; then
  KEY=$(cat "$KEYFILE")
  echo "  使用密钥: ${KEY:0:12}..."
  M=$(body_of "$GO_BASE/v1/models" -H "Authorization: Bearer $KEY")
  N=$(echo "$M" | grep -o '"id"' | wc -l)
  if [[ "$N" -gt 1 ]]; then
    ok "/v1/models 返回 $N 个模型"
  else
    bad "/v1/models 返回异常: ${M:0:200}"
  fi

  echo "  发起一次真实 chat 请求（会消耗少量额度）..."
  R=$(curl -s -m 60 -X POST "$GO_BASE/v1/chat/completions" \
    -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
    -d '{"model":"agnes-3.0-flash","messages":[{"role":"user","content":"hi"}],"max_tokens":8}' 2>/dev/null)
  if echo "$R" | grep -q '"choices"'; then
    ok "chat 请求成功返回 choices"
  elif echo "$R" | grep -q '"error"'; then
    bad "chat 请求失败: ${R:0:200}"
    note "上游限流/余额不足也会导致失败，可换模型或稍后重试"
  else
    bad "chat 响应无法识别: ${R:0:200}"
  fi
else
  note "跳过：未找到 $KEYFILE"
  note "如需完整验证，先创建临时密钥："
  note "  php -r 'require \"$SITE_ROOT/common/bootstrap.php\"; \$p=\"sk-smoke-\".bin2hex(random_bytes(8));"
  note "    db()->prepare(\"INSERT INTO client_keys (user_id,name,key_value,key_type,key_tiers,enabled) VALUES (NULL,?,?,5,15,1)\")"
  note "    ->execute([\"smoke-test\", key_hash(\$p)]); echo \$p;' > $KEYFILE"
fi

# ---------- 6. 数据库连通与计费 ----------
echo
echo "[6/6] 数据与计费"
if [[ -f "$SITE_ROOT/common/bootstrap.php" ]]; then
  OUT=$(php -r "require '$SITE_ROOT/common/bootstrap.php';
    \$r = db()->query('SELECT COUNT(*) c FROM request_logs WHERE created_at >= DATE_SUB(NOW(), INTERVAL 30 MINUTE)')->fetch();
    \$b = db()->query('SELECT COUNT(*) c FROM balance_logs WHERE created_at >= DATE_SUB(NOW(), INTERVAL 30 MINUTE) AND type=\"consume\"')->fetch();
    \$t = db()->query('SELECT total_tokens FROM usage_totals WHERE id=1')->fetchColumn();
    echo \$r['c'], '|', \$b['c'], '|', \$t;" 2>/dev/null | tail -1)
  REQ=$(echo "$OUT" | cut -d'|' -f1)
  CONS=$(echo "$OUT" | cut -d'|' -f2)
  TOT=$(echo "$OUT" | cut -d'|' -f3)
  if [[ -n "$REQ" ]]; then
    ok "近30分钟请求 $REQ 次，消费流水 $CONS 笔，累计 token $TOT"
    if [[ "$REQ" -eq 0 ]]; then
      note "请求数为 0 可能是确实没流量；若刚发过请求仍为 0，说明日志未落库"
    fi
  else
    bad "数据库查询失败"
  fi
else
  note "跳过：$SITE_ROOT/common/bootstrap.php 不存在"
fi

echo
echo "=============================================="
if [[ "$FAIL" -eq 0 ]]; then
  green " 全部通过（$PASS 项）"
else
  red   " 通过 $PASS 项，失败 $FAIL 项"
fi
echo "=============================================="
echo

# 清理提示
if [[ -f "/tmp/smoke_key.txt" ]]; then
  gray "别忘了清理临时密钥："
  gray "  rm -f /tmp/smoke_key.txt"
  gray "  php -r 'require \"$SITE_ROOT/common/bootstrap.php\"; db()->exec(\"DELETE FROM client_keys WHERE name=\\\"smoke-test\\\"\");'"
fi

exit $(( FAIL > 0 ? 1 : 0 ))
