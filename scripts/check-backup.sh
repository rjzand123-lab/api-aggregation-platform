#!/usr/bin/env bash
# 备份与恢复验证辅助（默认只读，不做任何写入）。
#
# ## 用法
#
#   bash scripts/check-backup.sh                       # 只读检查敏感文件权限 + MySQL binlog + 打印步骤
#   bash scripts/check-backup.sh --backup <目录>       # 显式执行一次 mysqldump → gzip 校验 → 落盘
#   bash scripts/check-backup.sh --restore-test <库名> --dump-file <备份.sql.gz>
#                                                      # 显式恢复到独立 *_restore_test 库并比对表/行数
#
# ## 安全边界
#
#   - 默认模式只读：只读 config.json / .keys/enc.key、信息模式查询、打印步骤。
#   - --backup 只向指定目录写备份文件，不删除旧备份，不覆盖生产库。
#   - --restore-test 只允许库名以 _restore_test 结尾且不等于生产库；不会 DROP 任何库/表。
#   - 数据库密码写入 mktemp 创建的 0600 --defaults-extra-file，不进命令行参数、不打印。
#   - 不自动重启服务、不自动清理旧备份、不执行破坏性操作；步骤说明见
#     docs/operations/backup-restore.md。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

CONFIG="$ROOT/common/config.json"
ENC_KEY="$ROOT/.keys/enc.key"

MODE="check"
BACKUP_DIR=""
DUMP_FILE=""
RESTORE_DB=""
MYCNF=""
TMP_SQL=""
TMP_GZ=""

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }
warn()  { printf '\033[33m  ! %s\033[0m\n' "$*"; }
step()  { echo; echo "==> $*"; }
ok()    { green "  ✓ $*"; }
die()   { red   "  ✗ $*"; exit 1; }

usage() {
  sed -n '2,23p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

cleanup() {
  [ -n "$MYCNF" ] && rm -f "$MYCNF"
  [ -n "$TMP_SQL" ] && rm -f "$TMP_SQL"
  [ -n "$TMP_GZ" ] && rm -f "$TMP_GZ"
  return 0
}
trap cleanup EXIT

while [ $# -gt 0 ]; do
  case "$1" in
    --backup)       MODE="backup"; shift; BACKUP_DIR="${1:-}" ;;
    --restore-test) MODE="restore"; shift; RESTORE_DB="${1:-}" ;;
    --dump-file)    shift; DUMP_FILE="${1:-}" ;;
    -h|--help)      usage; exit 0 ;;
    *)              die "未知参数: $1（用 --help 看用法）" ;;
  esac
  shift
done

command -v python3 >/dev/null 2>&1 || die "缺少 python3，无法读取 common/config.json"

# ---------------------------------------------------------------- 1. 敏感文件
step "[1/4] 敏感文件与权限（只读）"

[ -f "$CONFIG" ] || die "缺少 $CONFIG（未安装或站点根不对）"
[ -f "$ENC_KEY" ] || die "缺少 $ENC_KEY（上游密钥加密主密钥，必须与配置一起备份）"

check_perm() {
  local path="$1" want="$2" mode
  mode="$(stat -c '%a' "$path" 2>/dev/null || echo '?')"
  case "$mode" in
    "$want"|400) ok "$path 权限 $mode（期望 $want）" ;;
    *) red "  ✗ $path 权限 $mode（期望 $want），请 chmod $want 后复核"; return 1 ;;
  esac
}

PERM_BAD=0
check_perm "$CONFIG" 600 || PERM_BAD=1
check_perm "$ENC_KEY" 600 || PERM_BAD=1
DIR_MODE="$(stat -c '%a' "$ROOT/.keys" 2>/dev/null || echo '?')"
if [ "$DIR_MODE" = "700" ]; then
  ok "$ROOT/.keys 目录权限 700"
else
  red "  ✗ $ROOT/.keys 目录权限 $DIR_MODE（期望 700）"
  PERM_BAD=1
fi
[ "$PERM_BAD" -eq 0 ] || die "敏感文件权限不合规，先修正再继续（备份文件也必须 600）"

# ---------------------------------------------------------------- 2. 配置参数
step "[2/4] 读取数据库连接参数（不打印密码）"

DB_NAME="$(python3 - "$CONFIG" <<'PY'
import json, sys
cfg = json.load(open(sys.argv[1], encoding='utf-8'))
db = cfg.get('db') or {}
name = str(db.get('name', '')).strip()
if not name:
    raise SystemExit('common/config.json 缺少 db.name')
print(name)
PY
)" || die "无法解析 common/config.json 的 db.name"

case "$DB_NAME" in
  *[!A-Za-z0-9_]*) die "db.name 含非法字符，拒绝继续: $DB_NAME" ;;
esac
ok "数据库名: $DB_NAME（密码仅写入临时 0600 配置文件）"

make_mycnf() {
  MYCNF="$(mktemp -t aiapigo-mycnf-XXXXXX)"
  chmod 600 "$MYCNF"
  python3 - "$CONFIG" "$MYCNF" <<'PY'
import json, sys
cfg = json.load(open(sys.argv[1], encoding='utf-8'))
db = cfg.get('db') or {}

def opt(v):
    s = str(v)
    s = s.replace('\\', '\\\\').replace('\n', '\\n').replace('\r', '\\r').replace('\t', '\\t').replace('"', '\\"')
    return '"' + s + '"'

lines = [
    '[client]',
    'host=' + opt(db.get('host', 'localhost')),
    'port=' + opt(db.get('port', 3306) or 3306),
    'user=' + opt(db.get('user', '')),
    'password=' + opt(db.get('pass', '')),
    'default-character-set=utf8mb4',
]
with open(sys.argv[2], 'w', encoding='utf-8') as fh:
    fh.write('\n'.join(lines) + '\n')
PY
  chmod 600 "$MYCNF"
}

# ---------------------------------------------------------------- 3. 工具与 binlog
step "[3/4] 工具与 MySQL binlog 状态（只读）"

for tool in mysql mysqldump gzip sha256sum; do
  if command -v "$tool" >/dev/null 2>&1; then
    ok "命令可用: $tool"
  else
    warn "未找到 $tool（对应模式会无法执行）"
  fi
done

BINLOG_ON="unknown"
if command -v mysql >/dev/null 2>&1; then
  make_mycnf
  BINLOG_OUT="$(mysql --defaults-extra-file="$MYCNF" -N -B \
    -e "SHOW VARIABLES WHERE Variable_name IN ('log_bin','binlog_format','server_id')" 2>&1 || true)"
  if printf '%s\n' "$BINLOG_OUT" | grep -q '^log_bin[[:space:]]'; then
    BINLOG_ON="$(printf '%s\n' "$BINLOG_OUT" | awk '$1=="log_bin"{print $2; exit}')"
    FORMAT="$(printf '%s\n' "$BINLOG_OUT" | awk '$1=="binlog_format"{print $2; exit}')"
    if [ "$BINLOG_ON" = "ON" ] || [ "$BINLOG_ON" = "1" ]; then
      ok "log_bin=$BINLOG_ON，binlog_format=${FORMAT:-未知}"
      [ "${FORMAT:-}" = "ROW" ] || warn "binlog_format 不是 ROW，按时间点恢复前请确认兼容性"
    else
      warn "log_bin=$BINLOG_ON：未开启 binlog，无法做时间点恢复（PITR），只能依赖全量备份"
    fi
  else
    warn "无法只读查询 MySQL 变量（服务/账号权限/网络问题），跳过 binlog 检查"
    gray "  · 输出: $(printf '%s' "$BINLOG_OUT" | tr '\n' ' ' | cut -c1-160)"
  fi
fi

# ---------------------------------------------------------------- 4. 模式分支
case "$MODE" in
  check)
    step "[4/4] 备份步骤（默认只读，不执行写入）"
    cat <<EOF
  1) MySQL 全量（显式执行）：
       bash scripts/check-backup.sh --backup /www/backup/api.yiqion.cn
     或手工用 0600 --defaults-extra-file 执行 mysqldump --single-transaction --quick \\
       --routines --triggers --events --hex-blob "$DB_NAME" | gzip > 文件.sql.gz
  2) 同时备份配置与密钥（手工、加密存放、不要进 git）：
       $CONFIG（600）、$ENC_KEY（600）
  3) 记录 binlog 位置（备份后执行 SHOW MASTER STATUS / SHOW BINARY LOG STATUS），
     与备份文件、sha256 一起归档；binlog 开启后可按位点做时间点恢复。
  4) 定期演练恢复：只恢复到独立库（库名以 _restore_test 结尾）：
       bash scripts/check-backup.sh --restore-test ${DB_NAME}_restore_test --dump-file <备份.sql.gz>
  5) 恢复后校验步骤见 docs/operations/backup-restore.md 的「验证清单」。
EOF
    green "  ✓ 只读检查完成（未执行任何数据库写入）"
    ;;

  backup)
    [ -n "$BACKUP_DIR" ] || die "--backup 需要指定目录，例如 --backup /www/backup/api.yiqion.cn"
    command -v mysqldump >/dev/null 2>&1 || die "缺少 mysqldump"
    command -v gzip >/dev/null 2>&1 || die "缺少 gzip"
    mkdir -p "$BACKUP_DIR"
    BACKUP_ABS="$(cd "$BACKUP_DIR" && pwd)"
    case "$BACKUP_ABS" in
      "$ROOT/static"*|"$ROOT/user"*|"$ROOT/yqapi"*)
        die "拒绝写入站点可公开访问目录: $BACKUP_ABS（请用 /www/backup/... 等 Web 根之外目录）" ;;
    esac
    case "$BACKUP_ABS" in
      "$ROOT"*) warn "备份目录位于站点根内，请确认 Nginx/Web 无法直接访问该路径" ;;
    esac
    step "[4/4] 执行全量备份（显式模式）"
    make_mycnf
    STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
    FINAL="$BACKUP_ABS/${DB_NAME}-${STAMP}.sql.gz"
    [ -e "$FINAL" ] && die "目标文件已存在: $FINAL"
    TMP_SQL="$BACKUP_ABS/.aiapigo-dump-$$.sql.tmp"
    TMP_GZ="$BACKUP_ABS/.aiapigo-dump-$$.sql.gz.tmp"
    mysqldump --defaults-extra-file="$MYCNF" --single-transaction --quick \
      --routines --triggers --events --hex-blob --default-character-set=utf8mb4 \
      "$DB_NAME" > "$TMP_SQL" || die "mysqldump 失败"
    SQL_SIZE="$(stat -c '%s' "$TMP_SQL" 2>/dev/null || echo 0)"
    [ "$SQL_SIZE" -ge 1024 ] || die "dump 内容过小（${SQL_SIZE} 字节），疑似失败，未生成备份"
    gzip -c "$TMP_SQL" > "$TMP_GZ" || die "gzip 压缩失败"
    gzip -t "$TMP_GZ" || die "gzip 校验失败"
    chmod 600 "$TMP_GZ"
    mv -f "$TMP_GZ" "$FINAL"
    TMP_GZ=""
    GZ_SIZE="$(stat -c '%s' "$FINAL" 2>/dev/null || echo 0)"
    HASH="$(sha256sum "$FINAL" | awk '{print $1}')"
    printf '%s  %s\n' "$HASH" "$(basename "$FINAL")" > "$FINAL.sha256"
    chmod 600 "$FINAL.sha256"
    ok "备份: $FINAL（压缩后 ${GZ_SIZE} 字节）"
    ok "sha256: $HASH（已写入 $FINAL.sha256）"
    # 记录 binlog 位点（只读查询；失败只告警不阻塞）
    if mysql --defaults-extra-file="$MYCNF" -N -B -e "SHOW MASTER STATUS" > "$FINAL.binlog.txt" 2>/dev/null; then
      chmod 600 "$FINAL.binlog.txt"
      ok "binlog 位点: $(cut -f1,2 "$FINAL.binlog.txt" | head -1)"
    elif mysql --defaults-extra-file="$MYCNF" -N -B -e "SHOW BINARY LOG STATUS" > "$FINAL.binlog.txt" 2>/dev/null; then
      chmod 600 "$FINAL.binlog.txt"
      ok "binlog 位点: $(cut -f1,2 "$FINAL.binlog.txt" | head -1)"
    else
      rm -f "$FINAL.binlog.txt"
      warn "未能读取 binlog 位点（MySQL 版本/权限/未开 binlog）；全量备份仍有效"
    fi
    echo
    cat <<EOF
  提醒：
    - 本次只备份了数据库；请另行加密备份 $CONFIG 与 $ENC_KEY（均 600）。
    - 不自动删除旧备份、不自动修复/重启服务；恢复验证用 --restore-test 到独立库。
    - 恢复与校验步骤见 docs/operations/backup-restore.md。
EOF
    ;;

  restore)
    [ -n "$RESTORE_DB" ] || die "--restore-test 需要指定独立库名（以 _restore_test 结尾）"
    [ -n "$DUMP_FILE" ] || die "--restore-test 需要 --dump-file <备份.sql.gz>"
    case "$RESTORE_DB" in
      *[!A-Za-z0-9_]*) die "目标库名含非法字符: $RESTORE_DB" ;;
    esac
    case "$RESTORE_DB" in
      *_restore_test) ;;
      *) die "目标库名必须以 _restore_test 结尾（防止误写到非测试库）: $RESTORE_DB" ;;
    esac
    [ "$RESTORE_DB" != "$DB_NAME" ] || die "目标库不能是生产库 $DB_NAME"
    [ -f "$DUMP_FILE" ] || die "备份文件不存在: $DUMP_FILE"
    command -v mysql >/dev/null 2>&1 || die "缺少 mysql"
    command -v gzip >/dev/null 2>&1 || die "缺少 gzip"
    gzip -t "$DUMP_FILE" || die "备份文件 gzip 校验失败: $DUMP_FILE"
    make_mycnf
    step "[4/4] 恢复到独立库并比对（显式模式，不碰生产库）"

    EXISTS="$(mysql --defaults-extra-file="$MYCNF" -N -B \
      -e "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='$RESTORE_DB'" 2>/dev/null || echo 0)"
    if [ "$EXISTS" = "1" ]; then
      TBL_N="$(mysql --defaults-extra-file="$MYCNF" -N -B \
        -e "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='$RESTORE_DB'" 2>/dev/null || echo 0)"
      [ "$TBL_N" = "0" ] || die "目标库 $RESTORE_DB 已存在且非空（$TBL_N 张表），拒绝覆盖；请先手工清理"
      ok "复用空库 $RESTORE_DB"
    else
      mysql --defaults-extra-file="$MYCNF" \
        -e "CREATE DATABASE \`$RESTORE_DB\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci" \
        || die "创建独立恢复库失败"
      ok "已创建独立恢复库 $RESTORE_DB"
    fi

    gzip -dc "$DUMP_FILE" | mysql --defaults-extra-file="$MYCNF" "$RESTORE_DB" \
      || die "导入恢复库失败（目标库保留现场，未清理）"

    src_tables="$(mysql --defaults-extra-file="$MYCNF" -N -B \
      -e "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='$DB_NAME'")"
    dst_tables="$(mysql --defaults-extra-file="$MYCNF" -N -B \
      -e "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='$RESTORE_DB'")"
    ok "表数量: 生产 $src_tables / 恢复 $dst_tables"
    SAME=1
    [ "$src_tables" = "$dst_tables" ] || SAME=0
    for tbl in users api_sources source_keys settings; do
      sc="$(mysql --defaults-extra-file="$MYCNF" -N -B -e "SELECT COUNT(*) FROM \`$DB_NAME\`.\`$tbl\`" 2>/dev/null || echo 'ERR')"
      dc="$(mysql --defaults-extra-file="$MYCNF" -N -B -e "SELECT COUNT(*) FROM \`$RESTORE_DB\`.\`$tbl\`" 2>/dev/null || echo 'ERR')"
      if [ "$sc" = "$dc" ] && [ "$sc" != "ERR" ]; then
        ok "行数一致: $tbl = $sc"
      else
        red "  ✗ 行数不一致: $tbl 生产=$sc 恢复=$dc"
        SAME=0
      fi
    done
    echo
    if [ "$SAME" -eq 1 ]; then
      green "  ✓ 恢复验证通过（数据比对一致；应用层恢复后校验见 docs/operations/backup-restore.md）"
      gray "  · 验证库 $RESTORE_DB 未自动删除；确认后可手工: DROP DATABASE \`$RESTORE_DB\`;"
    else
      red "  ✗ 恢复验证未通过：请检查备份完整性与恢复日志；验证库 $RESTORE_DB 保留现场"
      exit 1
    fi
    ;;
esac
