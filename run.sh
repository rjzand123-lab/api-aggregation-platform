#!/usr/bin/env bash
# 本文件是宝塔「Go 项目」面板的前台运行入口（分步自检 + exec 启动）。
#
# 为什么要这个脚本：宝塔的 Go 项目是 nohup 起进程，失败时面板只回一句
# 「启动失败」，具体是缺二进制、配置读不到、端口被占还是密钥没权限，
# 全靠自己翻日志猜。这里把启动前的每一项前置条件拆成编号步骤，
# 逐项打印 PASS/FAIL，并在失败时直接给出可执行的修复命令。
#
# 关键约定：末尾用 exec 让本脚本进程被 aiapigo 替换，
# 面板记录的 PID 就是真实服务进程；否则面板 stop 杀的是脚本，
# 服务会变成孤儿进程停不掉（ynxy 的 run.sh 同样为此用了 exec）。
#
# 用法：
#   面板「执行命令」填 /www/wwwroot/AIAPIGO/run.sh
#   手动前台调试：./run.sh
#   （面板会自动把 stdout 重定向到 /www/wwwlogs/go/AIAPIGO.log）
#
# 关联：cmd/aiapigo/main.go（参数默认值）、docs/SWITCHOVER.md（部署说明）
set -uo pipefail

# ---------------------------------------------------------------- 固定参数
# 单一来源在这里：改端口/站点根只改这两个变量，不用动面板。
HOST="0.0.0.0"
PORT=23188
MODE="${AIAPIGO_MODE:-all}"
case "$MODE" in all|worker|api) ;; *) echo "Invalid AIAPIGO_MODE" >&2; exit 1 ;; esac
LISTEN_ADDR="$HOST:$PORT"
BIN_NAME="aiapigo"

cd "$(dirname "$0")" || { echo "错误：无法进入脚本所在目录" >&2; exit 1; }
PROJECT_ROOT="$PWD"
SITE_ROOT="${SITE_ROOT:-$PROJECT_ROOT}"
# 构建产物默认在 bin/ 下；根目录也认（兼容手工 go build -o aiapigo）。
# 优先 bin/，且即使 bin/ 里还没有文件也把默认值定在 bin/，
# 这样「二进制缺失」的报错路径与修复命令里的路径始终一致，不会自相矛盾。
if [ -x "$PROJECT_ROOT/bin/$BIN_NAME" ]; then
  BIN="$PROJECT_ROOT/bin/$BIN_NAME"
elif [ -x "$PROJECT_ROOT/aiapigo-linux-amd64" ]; then
  BIN="$PROJECT_ROOT/aiapigo-linux-amd64"
elif [ -x "$PROJECT_ROOT/$BIN_NAME" ]; then
  BIN="$PROJECT_ROOT/$BIN_NAME"
else
  BIN="$PROJECT_ROOT/bin/$BIN_NAME"
fi



# ---------------------------------------------------------------- 输出工具
step=0
FAILED=0

ok()   { printf '  \033[32m[ OK ]\033[0m %s\n' "$*"; }
fail() { printf '  \033[31m[FAIL]\033[0m %s\n' "$*"; FAILED=1; }
warn() { printf '  \033[33m[WARN]\033[0m %s\n' "$*"; }
title() { step=$((step + 1)); printf '\n\033[36m步骤 %d：%s\033[0m\n' "$step" "$*"; }
hint() { printf '         \033[90m→ 修复：%s\033[0m\n' "$*"; }
die()  { printf '\n\033[31m启动中止：%s\033[0m\n' "$*" >&2; exit 1; }

printf '\033[1m== AIAPIGO 启动自检 ==\033[0m\n'
printf '项目根：%s\n二进制：%s\n监听  ：%s\n站点根：%s\n' "$PROJECT_ROOT" "$BIN" "$LISTEN_ADDR" "$SITE_ROOT"

# ---------------------------------------------------------------- 1 二进制
title "Linux 架构与二进制"
[[ "$(uname -s)" == Linux && "$(uname -m)" == x86_64 ]] || die "当前发行包需要 Linux x86_64"
if [ ! -e "$BIN" ]; then
  fail "二进制不存在：$BIN"
  hint "cd $PROJECT_ROOT && GOCACHE=/tmp/gocache-aiapigo go build -o bin/$BIN_NAME ./cmd/aiapigo"
  die "缺少可执行文件"
fi
if [ ! -x "$BIN" ]; then
  fail "二进制没有执行权限：$BIN"
  hint "chmod +x $BIN"
  die "执行权限缺失"
fi
ok "$(stat -c '%s 字节，属主 %U:%G' "$BIN")"

# ---------------------------------------------------------------- 2 站点根
title "站点根目录与配置文件可读"
if [ ! -d "$SITE_ROOT" ]; then
  fail "站点根不存在：$SITE_ROOT"
  hint "确认站点目录是否存在，并同步本脚本的 SITE_ROOT"
  die "站点根缺失"
fi
ok "目录存在"
# 配置文件：新部署是 config.json，老部署可能仍是 config.php（Go 两者都认，JSON 优先）
CONFIG_FILE=""
for f in common/config.json common/config.php; do
  if [ -r "$SITE_ROOT/$f" ]; then CONFIG_FILE="$f"; break; fi
done
if [ -z "$CONFIG_FILE" ] && [ ! -e "$SITE_ROOT/install/.installed" ] && [ ! -e "$SITE_ROOT/common" ] && [ ! -e "$SITE_ROOT/.keys" ]; then
  # 全新站点的安装入口只绑定本机，避免未授权的远程初始化。
  HOST="127.0.0.1"
  LISTEN_ADDR="$HOST:$PORT"
  warn "首次安装仅监听 $LISTEN_ADDR，请从本机访问 /install"
elif [ -n "$CONFIG_FILE" ]; then
  ok "$CONFIG_FILE 可读"
else
  fail "配置文件不可读（common/config.json 与 common/config.php 都不存在或权限不足）"
  hint "ls -l $SITE_ROOT/common/ ；未安装请先跑 ./bin/aiapigo -install -install-db -root $SITE_ROOT"
  hint "已安装则 chown www:www $SITE_ROOT/common/config.json  或改用运行用户 www"
fi
if [ -n "$CONFIG_FILE" ] && [ -r "$SITE_ROOT/.keys/enc.key" ]; then
  ok ".keys/enc.key 可读"
elif [ -n "$CONFIG_FILE" ]; then
  fail ".keys/enc.key 不可读（当前用户 $(id -un) 权限不足）"
  hint "chown www:www $SITE_ROOT/.keys/enc.key  或改用运行用户 www"
fi
[ "$FAILED" -eq 1 ] && die "站点配置不可读，服务起来也读不到数据库与密钥"

# ---------------------------------------------------------------- 3 runtime
# 注意：这里是本项目自己的 runtime/（AIAPIGO/runtime），不是 SITE_ROOT/runtime。
# 运行期状态（锁、标记、日志）属于进程而非站点内容；与站点内容混在一起
# 会让「站点根放内容」的划分失效，也容易撞上属主权限问题。
title "runtime 目录可写（日志与归档）"
RUNTIME_DIR="$PROJECT_ROOT/runtime"
if [ ! -d "$RUNTIME_DIR" ]; then
  if mkdir -p "$RUNTIME_DIR" 2>/dev/null; then
    ok "已创建 $RUNTIME_DIR"
  else
    fail "无法创建：$RUNTIME_DIR"
    hint "mkdir -p $RUNTIME_DIR && chown www:www $RUNTIME_DIR"
  fi
fi
if [ -d "$RUNTIME_DIR" ] && [ -w "$RUNTIME_DIR" ]; then
  ok "可写：$RUNTIME_DIR"
else
  warn "不可写：$RUNTIME_DIR"
  hint "chown -R www:www $RUNTIME_DIR"
  warn "服务仍可启动，但文件日志和归档可能不可用"
fi

# ---------------------------------------------------------------- 4 端口
title "监听端口未被占用"
if [ "$MODE" != worker ]; then
if command -v ss >/dev/null && grep -qE "[:.]$PORT[[:space:]]" <<<"$(ss -tln 2>/dev/null)"; then
  # 若占用者正是本项目已运行的进程，说明面板重复启动，直接报清楚
  holder="$(ss -tlnp 2>/dev/null | grep -E "[:.]$PORT[[:space:]]" | head -1)"
  fail "端口 $PORT 已被占用"
  printf '         \033[90m%s\033[0m\n' "$holder"
  hint "ss -tlnp | grep $PORT  然后 kill 掉旧进程，或修改本脚本 LISTEN_ADDR"
  die "端口冲突"
fi
if ! command -v ss >/dev/null; then
  hex_port="$(printf '%04X' "$PORT")"
  if awk -v p=":$hex_port" '$2 ~ p "$" && $4 == "0A" {busy=1} END {exit !busy}' /proc/net/tcp /proc/net/tcp6 2>/dev/null; then die "端口 $PORT 已被占用"; fi
fi
ok "端口 $PORT 空闲"
fi

# ---------------------------------------------------------------- 5 依赖
title "MySQL 与 Redis 连通性"
if command -v mysqladmin >/dev/null 2>&1; then
  if mysqladmin ping >/dev/null 2>&1; then ok "MySQL 响应正常"; else warn "mysqladmin 无响应（若用 socket 认证属正常，以服务日志为准）"; fi
else
  warn "未安装 mysqladmin，跳过（服务启动时会自检并明确报错）"
fi
if command -v redis-cli >/dev/null 2>&1; then
  if [ "$(redis-cli -h 127.0.0.1 ping 2>/dev/null)" = "PONG" ]; then ok "Redis 响应 PONG"; else warn "Redis 无响应，缓存将不可用"; fi
else
  warn "未安装 redis-cli，跳过"
fi

# ---------------------------------------------------------------- 6 启动
title "启动服务（exec 接管本进程，PID 即服务进程）"
ok "执行：$BIN -root $SITE_ROOT -addr $LISTEN_ADDR"
printf '\n'
# exec 不可省略：让面板持有真实服务 PID，stop/restart 才有效
exec "$BIN" -mode "$MODE" -node-id "${AIAPIGO_NODE_ID:-}" -root "$SITE_ROOT" -addr "$LISTEN_ADDR"
