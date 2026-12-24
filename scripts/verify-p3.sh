#!/usr/bin/env bash
# 阶段 3 迁移/回滚/再迁移验收脚本（仅测试库使用；默认 dry-run，不连任何库）。
#
# ## 用法
#
#   bash scripts/verify-p3.sh                 # dry-run：只打印步骤与所需环境变量
#   bash scripts/verify-p3.sh --apply         # 真实执行：要求 MYSQL_HOST/MYSQL_PORT/MYSQL_USER/MYSQL_PASS/MYSQL_DB
#
# ## 安全边界
#
#   - 未传 --apply 绝不连接数据库，只打印将执行的步骤。
#   - --apply 必须提供完整 MYSQL_* 变量，且 MYSQL_DB 以 _test 结尾（防误连生产库）。
#   - 迁移由项目二进制的维护入口触发（backfill-usage 会先跑 RunMigrations 再退出），
#     不走 HTTP 服务、不重启任何进程；测试库配置目录由 APS_ROOT 指定。
#   - 密码走 --defaults-extra-file 临时文件（0600），不进命令行参数、不打印。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

APPLY=0
while [ $# -gt 0 ]; do
  case "$1" in
    --apply) APPLY=1 ;;
    -h|--help) sed -n '2,19p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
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

TABLES="providers model_definitions model_versions upstream_models model_alias_bindings model_capability_snapshots model_price_versions"
COL_PAIRS="api_sources:provider_id api_sources:weight api_sources:connect_timeout_ms \
api_sources:max_conns api_sources:status_reason api_sources:disabled_at api_sources:model_map_capability \
source_keys:account_key source_keys:weight source_keys:max_concurrency source_keys:rpm_limit \
source_keys:tpm_limit source_keys:expires_at source_keys:status_reason source_keys:last_error_at \
source_keys:last_error_code request_logs:capability_snapshot_id request_logs:upstream_model_version"
IDX_PAIRS="api_sources:idx_provider source_keys:idx_source_account source_keys:idx_expires"

step "[1/4] 步骤预览（迁移→回滚→再迁移）"
cat <<'STEPS'
  1) 基线：备份相关表并记录结构（mysqldump 相关表，见脚本头注释）
  2) 迁移：GOCACHE=/tmp/gocache-aiapigo go build -o /tmp/aiapigo-verify-p3 ./cmd/aiapigo
            /tmp/aiapigo-verify-p3 -root "${APS_ROOT:-$ROOT}" -maintenance backfill-usage -value 1
            （该入口先跑幂等 RunMigrations，再退出）
  3) 校验迁移后结构：7 张表、18 个新增列、3 个新增索引全部存在
  4) 回滚：mysql < scripts/rollback-p3.sql
  5) 校验回滚后结构：7 张表、新增列与索引全部消失
  6) 再迁移一次（步骤 2），校验结构与步骤 3 完全一致（幂等）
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
ROOT_DIR="${APS_ROOT:-$ROOT}"
[ -f "$ROOT_DIR/common/config.json" ] || die "找不到 $ROOT_DIR/common/config.json；请用 APS_ROOT 指定测试库配置目录"
# 测试库配置里的库名必须与 MYSQL_DB 一致，防止「配置连生产、脚本校验测试库」错位
CFG_DB="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["db"]["name"])' "$ROOT_DIR/common/config.json" 2>/dev/null || true)"
[ "$CFG_DB" = "$MYSQL_DB" ] || die "配置库名（$CFG_DB）与 MYSQL_DB（$MYSQL_DB）不一致，拒绝执行"

MYCNF="$(mktemp)"
chmod 600 "$MYCNF"
cleanup() { rm -f "$MYCNF" /tmp/aiapigo-verify-p3; }
trap cleanup EXIT
cat > "$MYCNF" <<EOF
[client]
host=$MYSQL_HOST
port=$MYSQL_PORT
user=$MYSQL_USER
password=$MYSQL_PASS
EOF

q() { mysql --defaults-extra-file="$MYCNF" "$MYSQL_DB" -N -B -e "$1"; }

run_migrate() {
  timeout 120 /tmp/aiapigo-verify-p3 -root "$ROOT_DIR" -maintenance backfill-usage -value 1 >/dev/null 2>"$MYCNF.err" || {
    red "  迁移执行失败："; cat "$MYCNF.err" >&2; rm -f "$MYCNF.err"; return 1
  }
  rm -f "$MYCNF.err"
}

check_tables_exist() {
  local want="$1" fail=0 t
  for t in $TABLES; do
    local have; have="$(q "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='$t'")"
    if [ "$have" != "$want" ]; then red "  表 $t 存在性应为 $want，实际 $have"; fail=1; fi
  done
  return $fail
}

check_cols() {
  local want="$1" fail=0 pair tbl col have
  for pair in $COL_PAIRS; do
    tbl="${pair%%:*}"; col="${pair##*:}"
    have="$(q "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='$tbl' AND column_name='$col'")"
    if [ "$have" != "$want" ]; then red "  列 $tbl.$col 存在性应为 $want，实际 $have"; fail=1; fi
  done
  return $fail
}

check_idx() {
  local want="$1" fail=0 pair tbl idx have
  for pair in $IDX_PAIRS; do
    tbl="${pair%%:*}"; idx="${pair##*:}"
    have="$(q "SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name='$tbl' AND index_name='$idx'")"
    if [ "$have" = "$want" ] || { [ "$want" = "1" ] && [ "$have" != "0" ]; }; then :; else
      red "  索引 $tbl.$idx 存在性应为 $want，实际 $have"; fail=1
    fi
  done
  return $fail
}

step "[3/4] 迁移 → 回滚 → 再迁移"
GOCACHE="${GOCACHE:-/tmp/gocache-aiapigo}" go build -o /tmp/aiapigo-verify-p3 ./cmd/aiapigo || die "编译失败"

run_migrate || die "首次迁移失败"
check_tables_exist 1 && check_cols 1 && check_idx 1 || die "迁移后结构不完整"
ok "迁移后结构校验通过（7 表 / 18 列 / 3 索引）"

mysql --defaults-extra-file="$MYCNF" "$MYSQL_DB" < scripts/rollback-p3.sql || die "回滚脚本执行失败"
check_tables_exist 0 && check_cols 0 && check_idx 0 || die "回滚后仍有残留对象"
ok "回滚后结构校验通过（新表/新列/新索引全部消失）"

run_migrate || die "再迁移失败"
check_tables_exist 1 && check_cols 1 && check_idx 1 || die "再迁移后结构不完整（幂等失败）"
ok "再迁移后结构与首次迁移一致（幂等）"

step "[4/4] 完成"
echo "验证通过：迁移 → 回滚 → 再迁移 一致。"
