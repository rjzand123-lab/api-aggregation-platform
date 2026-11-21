#!/bin/bash
# 计费对拍：同一请求分别走 Go 与 PHP，比对扣费是否分毫不差。
#
# 为什么这是切换前必须验证的：计费一旦错，用户余额就会错，
# 而余额是「不可自动修复」的数据（无法区分是扣错了还是真的消费了）。
#
# 方法：建两个独立测试用户（Go 一个、PHP 一个），各自给相同余额，
# 用相同密钥档位、相同模型参数各发一次请求，比对：
#   1. 扣费金额（balance_logs.amount）
#   2. 累计已用（client_keys.quota_used）
#   3. token 统计（prompt/completion/cached）
#
# 注意：上游返回的 token 数每次可能略有不同（模型输出长度波动），
# 因此判据是「按各自 token 算出的单价一致」，而非「绝对金额相同」。
set -uo pipefail

BASE_GO="${GO_BASE:-http://127.0.0.1:23188}"
BASE_PHP="${PHP_BASE:-http://127.0.0.4}"
SITE_ROOT="${SITE_ROOT:-/www/wwwroot/aiapi.yiqit.top}"

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }

cleanup() {
  php -r "require '$SITE_ROOT/common/bootstrap.php';
foreach (db()->query(\"SELECT id FROM users WHERE username LIKE 'billtest%'\") as \$r) {
  \$id = (int)\$r['id'];
  db()->exec(\"DELETE FROM balance_logs WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM request_logs WHERE client_key_id IN (SELECT id FROM client_keys WHERE user_id=\$id)\");
  db()->exec(\"DELETE FROM client_keys WHERE user_id=\$id\");
  db()->exec(\"DELETE FROM users WHERE id=\$id\");
}
db()->exec(\"DELETE FROM rate_counters WHERE ckey LIKE 'thr:%'\");
echo 'cleaned';" 2>/dev/null | tail -1
}
trap cleanup EXIT

cleanup >/dev/null
echo "=============================================="
echo " 计费对拍测试"
echo "=============================================="

# ---- 建两个对等测试用户 + 密钥 ----
setup_user() {
  local tag="$1"
  php -r "require '$SITE_ROOT/common/bootstrap.php';
\$plain = 'sk-bill-' . bin2hex(random_bytes(12));
db()->prepare('INSERT INTO users (username,pass_hash,level,enabled,balance,granted_balance) VALUES (?,?,2,1,50,0)')
  ->execute(['$tag', password_hash('Bill1234', PASSWORD_ARGON2ID)]);
\$uid = (int)db()->lastInsertId();
db()->prepare('INSERT INTO client_keys (user_id,name,key_value,key_type,key_tiers,enabled) VALUES (?,?,?,5,15,1)')
  ->execute([\$uid, '$tag-key', key_hash(\$plain)]);
echo \$uid, '|', \$plain;" 2>/dev/null | tail -1
}

GO_INFO=$(setup_user "billtest_go")
PHP_INFO=$(setup_user "billtest_php")
GO_UID=$(echo "$GO_INFO" | cut -d'|' -f1)
GO_KEY=$(echo "$GO_INFO" | cut -d'|' -f2)
PHP_UID=$(echo "$PHP_INFO" | cut -d'|' -f1)
PHP_KEY=$(echo "$PHP_INFO" | cut -d'|' -f2)
green "Go  用户 uid=$GO_UID"
green "PHP 用户 uid=$PHP_UID"
echo

MODEL="${BILL_MODEL:-agnes-3.0-flash}"
echo "测试模型: $MODEL（当前时段: 空闲/高峰按实际）"
echo

# ---- 各发一次非流式请求 ----
REQ_BODY='{"model":"'$MODEL'","messages":[{"role":"user","content":"请只回复数字 42"}],"max_tokens":16}'

echo "[1] Go 侧请求"
GO_RESP=$(curl -s -m 60 -X POST "$BASE_GO/v1/chat/completions" \
  -H "Authorization: Bearer $GO_KEY" -H 'Content-Type: application/json' -d "$REQ_BODY" 2>/dev/null)
echo "$GO_RESP" | head -c 150; echo
echo
echo "[2] PHP 侧请求"
PHP_RESP=$(curl -s -m 60 -X POST "$BASE_PHP/v1/chat/completions" \
  -H "Authorization: Bearer $PHP_KEY" -H 'X-Forwarded-Proto: https' -H 'CF-Ray: billtest' \
  -H 'Content-Type: application/json' -d "$REQ_BODY" 2>/dev/null)
echo "$PHP_RESP" | head -c 150; echo

sleep 3   # 等日志/扣费落库（Go 侧是异步写的）

echo
echo "[3] 扣费对比"
php -r "require '$SITE_ROOT/common/bootstrap.php';
require_once '$SITE_ROOT/common/billing.php';

function ledger(int \$uid): array {
  \$r = db()->query(\"SELECT COALESCE(SUM(-amount),0) spent, COUNT(*) n FROM balance_logs WHERE user_id=\$uid AND type='consume'\")->fetch();
  \$k = db()->query(\"SELECT COALESCE(quota_used,0) q FROM client_keys WHERE user_id=\$uid LIMIT 1\")->fetch();
  \$t = db()->query(\"SELECT COALESCE(SUM(prompt_tokens),0) p, COALESCE(SUM(completion_tokens),0) c, COALESCE(SUM(cached_tokens),0) ca
                       FROM request_logs WHERE client_key_id IN (SELECT id FROM client_keys WHERE user_id=\$uid)\")->fetch();
  return ['spent'=>(float)\$r['spent'], 'n'=>(int)\$r['n'], 'quota'=>(float)(\$k['q']??0),
          'p'=>(int)\$t['p'], 'c'=>(int)\$t['c'], 'ca'=>(int)\$t['ca']];
}

\$g = ledger($GO_UID); \$p = ledger($PHP_UID);
printf(\"  Go : 流水 %d 笔 消费 %.6f  quota_used %.6f  tokens %d+%d(缓存%d)\\n\", \$g['n'], \$g['spent'], \$g['quota'], \$g['p'], \$g['c'], \$g['ca']);
printf(\"  PHP: 流水 %d 笔 消费 %.6f  quota_used %.6f  tokens %d+%d(缓存%d)\\n\", \$p['n'], \$p['spent'], \$p['quota'], \$p['p'], \$p['c'], \$p['ca']);

// 单价一致性：用各自 token 与实际扣费反算单价，应相同
\$gr = \$g['p'] + \$g['c'] > 0 ? \$g['spent'] / (\$g['p'] + \$g['c']) : 0;
\$pr = \$p['p'] + \$p['c'] > 0 ? \$p['spent'] / (\$p['p'] + \$p['c']) : 0;
printf(\"  综合单价 Go=%.9f  PHP=%.9f  差异=%s\\n\", \$gr, \$pr, abs(\$gr-\$pr) < 1e-9 ? '一致' : '不一致');
echo \$g['n'] > 0 && \$p['n'] > 0 ? \"  流水: 双方都有记录\\n\" : \"  流水: 有一方缺失（Go=\$g[n] PHP=\$p[n]）\\n\";
// quota_used 应等于流水总额
printf(\"  quota_used 与流水一致性: Go=%s PHP=%s\\n\",
  abs(\$g['quota'] - \$g['spent']) < 1e-6 ? 'OK' : '不一致',
  abs(\$p['quota'] - \$p['spent']) < 1e-6 ? 'OK' : '不一致');
" 2>/dev/null | grep -v Warning

echo
echo "=============================================="
