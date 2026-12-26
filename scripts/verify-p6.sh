#!/usr/bin/env bash
# 阶段 6（计费/账本/TokenPlan）只读验收脚本（仅测试库使用；默认 dry-run，不连任何库）。
#
# ## 用法
#
#   bash scripts/verify-p6.sh                 # dry-run：只打印要检查的项与所需环境变量
#   bash scripts/verify-p6.sh --apply         # 真实执行：要求 MYSQL_HOST/MYSQL_USER/MYSQL_PASS/MYSQL_DB
#
# ## 检查内容（全部只读，不改任何数据）
#
#   1) 阶段 6 新表是否齐全（账本域 / 价格域 / 对账域 / TokenPlan 域）
#   2) billing_v2 与 grantbatch_legacy_consume 当前值
#   3) 账户余额与账本净额核对：
#        money_accounts.available_u + frozen_u  vs  SUM(ledger_entries.amount_u) 按账户
#      差异为 0 才算通过（任何非 0 差异都会被打印出来，退出码 1）
#   4) 过期仍 active 的 hold 数量（孤儿 hold，应被恢复 Worker 处理）
#   5) TokenPlan 额度核对：quota_tokens_used + quota_tokens_reserved <= quota_tokens_total
#      且 quota_tokens_used == SUM(token_plan_consumptions.billed_tokens)
#
# ## 安全边界
#
#   - 未传 --apply 绝不连接数据库，只打印将执行的检查。
#   - --apply 必须提供完整 MYSQL_* 变量，且 MYSQL_DB 以 _test 结尾（防误连生产库）。
#   - 只执行 SELECT / SHOW，不执行任何 INSERT/UPDATE/DELETE/DDL。
#   - 密码走 --defaults-extra-file 临时文件（0600），不进命令行参数、不打印。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

APPLY=0
while [ $# -gt 0 ]; do
  case "$1" in
    --apply) APPLY=1 ;;
    -h|--help) sed -n '2,32p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "未知参数: $1（用 --help 看用法）" >&2; exit 2 ;;
  esac
  shift
done

MYSQL_HOST="${MYSQL_HOST:-}"
MYSQL_PORT="${MYSQL_PORT:-3306}"
MYSQL_USER="${MYSQL_USER:-}"
MYSQL_PASS="${MYSQL_PASS:-}"
MYSQL_DB="${MYSQL_DB:-}"

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
step()  { echo; echo "==> $*"; }
ok()    { green "  ✓ $*"; }
die()   { red   "  ✗ $*"; exit 1; }

TABLES="money_accounts ledger_entries holds price_versions price_rules_v2 price_snapshots \
reconciliation_runs finance_anomalies balance_logs_v2 resource_pools token_plans token_plan_purchases \
token_plan_consumptions token_plan_reservations token_plan_refunds"

step "[1/4] 检查项预览（只读）"
cat <<'STEPS'
  1) 新表存在性：账本域 3 张、价格域 3 张、对账域 2 张、长期流水 1 张、TokenPlan 域 7 张（共 14 张）
  2) 开关当前值：billing_v2（0=旧路径 / 1=新账本）、grantbatch_legacy_consume（0=退役 / 1=旧入口）
  3) 余额与账本核对：
       SELECT a.id, a.available_u + a.frozen_u AS bal_u,
              COALESCE(SUM(e.amount_u), 0) AS ledger_u
         FROM money_accounts a
         LEFT JOIN ledger_entries e ON e.account_id = a.id
        GROUP BY a.id
       HAVING bal_u <> ledger_u
     期望 0 行（无差异）。
  4) 过期仍 active 的 hold 数量：
       SELECT COUNT(*) FROM holds
        WHERE status = 'active'
          AND (expires_at = 0 OR expires_at <= <now_ts>)
          AND (lease_until = 0 OR lease_until <= <now_ts>)
     期望为 0（或由恢复 Worker 已处理）。
  5) TokenPlan 额度核对：
       SELECT p.id, p.quota_tokens_total, p.quota_tokens_used, p.quota_tokens_reserved,
              COALESCE((SELECT SUM(c.billed_tokens) FROM token_plan_consumptions c
                         WHERE c.purchase_id = p.id), 0) AS consumed_detail
         FROM token_plan_purchases p WHERE p.status <> 'refunded'
     期望：used + reserved <= total 且 used == consumed_detail。
STEPS

if [ "$APPLY" -ne 1 ]; then
  echo
  echo "dry-run 结束。真实执行需显式传 --apply 且设置 MYSQL_HOST/MYSQL_USER/MYSQL_PASS/MYSQL_DB（库名以 _test 结尾）。"
  exit 0
fi

step "[2/4] 环境校验"
for v in MYSQL_HOST MYSQL_USER MYSQL_PASS MYSQL_DB; do
  [ -n "${!v:-}" ] || die "缺少环境变量 $v（--apply 必须提供完整 MYSQL_* 配置）"
done
case "$MYSQL_DB" in
  *_test) ok "目标库为测试库: $MYSQL_DB" ;;
  *) die "拒绝执行：MYSQL_DB=$MYSQL_DB 不以 _test 结尾（防止误连生产库）" ;;
esac
command -v mysql >/dev/null 2>&1 || die "缺少 mysql 客户端"

MYCNF="$(mktemp)"
chmod 600 "$MYCNF"
cleanup() { rm -f "$MYCNF"; }
trap cleanup EXIT
cat > "$MYCNF" <<EOF
[client]
host=$MYSQL_HOST
port=$MYSQL_PORT
user=$MYSQL_USER
password=$MYSQL_PASS
EOF

q() { mysql --defaults-extra-file="$MYCNF" "$MYSQL_DB" -N -B -e "$1"; }

step "[3/4] 只读检查"

# 1) 新表
missing=0
for t in $TABLES; do
  have="$(q "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='$t'")"
  if [ "$have" != "1" ]; then
    red "  缺表: $t"
    missing=$((missing + 1))
  fi
done
if [ "$missing" -eq 0 ]; then ok "13 张阶段 6 新表全部存在"; else die "缺少 $missing 张新表（先跑一次迁移）"; fi

# 2) 开关当前值
bv2="$(q "SELECT svalue FROM settings WHERE skey='billing_v2' LIMIT 1" 2>/dev/null || true)"
[ -n "$bv2" ] || bv2="(未设置=默认0)"
glc="$(q "SELECT svalue FROM settings WHERE skey='grantbatch_legacy_consume' LIMIT 1" 2>/dev/null || true)"
[ -n "$glc" ] || glc="(未设置=默认1)"
echo "  billing_v2 = $bv2"
echo "  grantbatch_legacy_consume = $glc"

# 3) 余额 vs 账本净额
mismatch="$(q "SELECT a.id, a.available_u + a.frozen_u AS bal_u, COALESCE(SUM(e.amount_u), 0) AS ledger_u
  FROM money_accounts a LEFT JOIN ledger_entries e ON e.account_id = a.id
  GROUP BY a.id HAVING bal_u <> ledger_u")"
if [ -z "$mismatch" ]; then
  ok "账户余额 = 账本净额（无差异）"
else
  red "  发现账户余额与账本净额不一致："
  echo "$mismatch" | sed 's/^/    /'
  die "余额/账本存在差异（见上表）"
fi

# 4) 过期 active hold
now_ts="$(date +%s)"
orphan="$(q "SELECT COUNT(*) FROM holds WHERE status='active'
  AND (expires_at = 0 OR expires_at <= $now_ts)
  AND (lease_until = 0 OR lease_until <= $now_ts)")"
if [ "$orphan" = "0" ]; then
  ok "无过期的 active hold"
else
  red "  过期仍 active 的 hold: $orphan 条（等待恢复 Worker 处理或人工核对）"
  die "存在过期 active hold"
fi

# 5) TokenPlan 额度核对
tp_bad="$(q "SELECT p.id, p.quota_tokens_total, p.quota_tokens_used, p.quota_tokens_reserved,
    COALESCE((SELECT SUM(c.billed_tokens) FROM token_plan_consumptions c WHERE c.purchase_id = p.id), 0) AS consumed_detail
  FROM token_plan_purchases p WHERE p.status <> 'refunded'")"
if [ -z "$tp_bad" ]; then
  ok "无退回的 TokenPlan 购买单需要核对"
else
  bad=0
  while IFS=$'\t' read -r pid total used reserved detail; do
    [ -n "$pid" ] || continue
    if [ "$used" != "$detail" ]; then
      red "  套餐 #$pid 已用($used) != 消费明细合计($detail)"
      bad=1
    fi
    if [ $((used + reserved)) -gt "$total" ]; then
      red "  套餐 #$pid 已用+预留($((used + reserved))) > 总额度($total)"
      bad=1
    fi
  done <<< "$tp_bad"
  if [ "$bad" -eq 0 ]; then ok "TokenPlan 额度核对通过"; else die "TokenPlan 额度核对失败（见上）"; fi
fi

step "[4/4] 完成"
echo "验证通过：阶段 6 结构/开关/账本/TokenPlan 只读检查全部正常。"
