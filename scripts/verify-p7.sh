#!/usr/bin/env bash
# 阶段 7（用户权限、安全与风控）只读验收脚本（仅测试库使用；默认 dry-run，不连任何库）。
#
# ## 用法
#
#   bash scripts/verify-p7.sh                 # dry-run：只打印要检查的项与所需环境变量
#   bash scripts/verify-p7.sh --apply         # 真实执行：要求 MYSQL_HOST/MYSQL_USER/MYSQL_PASS/MYSQL_DB
#
# ## 检查内容（全部只读，不改任何数据）
#
#   1) 阶段 7 新表是否齐全（RBAC 2 张 + 风控/审计/防重放 3 张）
#   2) 新增列是否齐全（admins.role_id + client_keys 6 列）
#   3) 内置角色与权限点：super_admin 是否存在且拥有 '*'；存量管理员 role_id NULL 数量
#   4) 风险事件与审计：表可查、计数可读
#   5) 风控开关当前值（risk_auto_disable_key 必须为 0，默认仅告警不自动禁用）
#   6) used_nonces 过期行数量（提示清理）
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
    -h|--help) sed -n '2,30p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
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

TABLES="admin_roles admin_role_permissions risk_events admin_audit_logs used_nonces"
KEY_COLS="ip_whitelist ip_blacklist allowed_models allowed_sources max_concurrent tpm_limit"

step "[1/5] 检查项预览（只读）"
cat <<'STEPS'
  1) 新表存在性：RBAC 2 张（admin_roles / admin_role_permissions）、风控 3 张（risk_events / admin_audit_logs / used_nonces）
  2) 新增列：admins.role_id + client_keys 6 列（IP 白/黑名单、模型/源权限、并发、TPM）
  3) 内置角色：super_admin 存在且拥有 '*'；role_id IS NULL 的存量管理员视为超管
  4) 风险事件与管理审计：表可查、计数可读
  5) 风控开关：risk_auto_disable_key 必须为 0（默认仅告警不自动禁用）
  6) used_nonces 过期行数量（仅提示清理，不影响防重放正确性）
STEPS

if [ "$APPLY" -ne 1 ]; then
  echo
  echo "dry-run 结束。真实执行需显式传 --apply 且设置 MYSQL_HOST/MYSQL_USER/MYSQL_PASS/MYSQL_DB（库名以 _test 结尾）。"
  exit 0
fi

step "[2/5] 环境校验"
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

step "[3/5] 只读检查"

# 1) 新表
missing=0
for t in $TABLES; do
  have="$(q "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='$t'")"
  if [ "$have" != "1" ]; then
    red "  缺表: $t"
    missing=$((missing + 1))
  fi
done
if [ "$missing" -eq 0 ]; then ok "5 张阶段 7 新表全部存在"; else die "缺少 $missing 张新表（先跑一次迁移）"; fi

# 2) 新增列
col_missing=0
has_role="$(q "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='admins' AND column_name='role_id'")"
[ "$has_role" = "1" ] || { red "  缺列: admins.role_id"; col_missing=$((col_missing + 1)); }
for c in $KEY_COLS; do
  have="$(q "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='client_keys' AND column_name='$c'")"
  if [ "$have" != "1" ]; then
    red "  缺列: client_keys.$c"
    col_missing=$((col_missing + 1))
  fi
done
if [ "$col_missing" -eq 0 ]; then ok "admins.role_id 与 client_keys 6 列全部存在"; else die "缺少 $col_missing 个新增列"; fi

# 3) 内置角色与存量超管
super_cnt="$(q "SELECT COUNT(*) FROM admin_roles WHERE code='super_admin'")"
[ "$super_cnt" = "1" ] || die "内置角色 super_admin 缺失（EnsureBuiltinRoles 未执行）"
star_cnt="$(q "SELECT COUNT(*) FROM admin_role_permissions p JOIN admin_roles r ON r.id=p.role_id WHERE r.code='super_admin' AND p.perm='*'")"
[ "$star_cnt" = "1" ] || die "super_admin 缺少 '*' 权限点"
ok "super_admin 角色存在且拥有 '*' 权限点"
null_admins="$(q "SELECT COUNT(*) FROM admins WHERE role_id IS NULL")"
echo "  role_id IS NULL（视为超管）的管理员数: $null_admins"

# 4) 风险事件与审计可查
re_cnt="$(q "SELECT COUNT(*) FROM risk_events")"
aa_cnt="$(q "SELECT COUNT(*) FROM admin_audit_logs")"
ok "risk_events=$re_cnt 条，admin_audit_logs=$aa_cnt 条（表可查）"

# 5) 风控自动禁用开关
auto="$(q "SELECT svalue FROM settings WHERE skey='risk_auto_disable_key' LIMIT 1" 2>/dev/null || true)"
[ -n "$auto" ] || auto="(未设置=默认0)"
echo "  risk_auto_disable_key = $auto"
if [ "$auto" = "1" ]; then
  die "risk_auto_disable_key=1：风控命中会自动禁用 Key（默认应仅告警），请确认是有意开启"
fi
ok "风控默认仅告警（不自动禁用 Key）"

# 6) used_nonces 过期行（提示）
expired="$(q "SELECT COUNT(*) FROM used_nonces WHERE expires_at < NOW()")"
echo "  used_nonces 过期行: $expired（由清理任务删除，仅提示）"

step "[4/5] 完成"
echo "验证通过：阶段 7 结构/角色/风控/开关只读检查全部正常。"
