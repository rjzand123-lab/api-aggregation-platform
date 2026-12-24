#!/usr/bin/env bash
# 一键编译（2026-12-11 重写）：检查 → 编译 → 刷新静态资源版本号，一条命令到底。
#
# ## 用法
#
#   bash scripts/build.sh              # 全量：前置检查 + 全核编译 + 刷新 ?v=
#   bash scripts/build.sh --check      # 同上，但产物写临时文件，不覆盖 bin/aiapigo
#   bash scripts/build.sh --no-assets  # 不改写 HTML 里的 ?v=（只读核对/不想动页面时）
#   bash scripts/build.sh --jobs 8     # 手动指定并行度（默认按核数×内存自动算）
#
# ## 为什么默认吃满全核
#
# 单核慢慢跑是工具的历史包袱，不是机器限制。Go 编译是纯 CPU 活，
# 本机 16 核 20G，默认就该全上。但并发要留闸门：按可用内存反推并行度，
# OOM 重跑比慢一点更贵（dmesg 里的 oom-kill 出现即说明给多了）。
#
# ## 为什么产物先写临时名再改名
#
# 直接 `go build -o bin/aiapigo` 会先截断旧文件：编译中途失败，
# 磁盘上就只剩半截程序，面板重启直接起不来。写成 bin/.aiapigo.new.$$
# 再 mv 覆盖是原子的——要么是完整新程序，要么还是完整旧程序。
#
# ## 为什么不在这里重启
#
# 项目铁律：只编译，不重启。重启由用户在宝塔面板手动点。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

CHECK=0
DO_ASSETS=1
JOBS=""

usage() {
  sed -n '4,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

while [ $# -gt 0 ]; do
  case "$1" in
    --check)     CHECK=1 ;;
    --no-assets) DO_ASSETS=0 ;;
    --jobs)      shift; JOBS="${1:-}" ;;
    -h|--help)   usage; exit 0 ;;
    *)           echo "未知参数: $1（用 --help 看用法）" >&2; exit 2 ;;
  esac
  shift
done

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }
step()  { echo; echo "==> $*"; }
ok()    { green "  ✓ $*"; }
die()   { red   "  ✗ $*"; exit 1; }

# ---------------------------------------------------------------- 1. 并行度
step "[1/6] 并行度与环境"

CORES="$(nproc 2>/dev/null || echo 4)"
if [ -z "$JOBS" ]; then
  # 每个编译进程按 ~700MB 估算峰值；可用内存不够就自动降，避免 OOM 重跑。
  MEM_MB="$(awk '/^MemAvailable:/{print int($2/1024)}' /proc/meminfo 2>/dev/null || echo 4096)"
  BY_MEM=$(( MEM_MB / 700 ))
  [ "$BY_MEM" -lt 1 ] && BY_MEM=1
  JOBS="$CORES"
  [ "$BY_MEM" -lt "$JOBS" ] && JOBS="$BY_MEM"
fi
case "$JOBS" in ''|*[!0-9]*) die "--jobs 必须是正整数，收到: $JOBS" ;; esac
[ "$JOBS" -ge 1 ] || die "--jobs 必须 ≥ 1"

export GOMAXPROCS="$JOBS"
export CGO_ENABLED=0            # 静态链接：换机器/换镜像都不会因缺 so 起不来
export MAKEFLAGS="-j$JOBS"      # 部分构建链会继承它
export GOCACHE="${GOCACHE:-/tmp/gocache-aiapigo}"
GOTMPDIR="$(mktemp -d -t aiapigo-gotmp-XXXXXX)"
export GOTMPDIR
TMP_OUT=""
cleanup() {
  rm -rf "$GOTMPDIR"
  if [ -n "$TMP_OUT" ]; then rm -f "$TMP_OUT"; fi
  # 结尾必须是成功状态：EXIT 陷阱里最后一个命令失败会改写整个脚本的退出码，
  # 编成功了却报 1，接进别处就会误判成失败。
  return 0
}
trap cleanup EXIT

command -v go >/dev/null 2>&1 || die "找不到 go 命令（PATH 里没有）"
ok "CPU $CORES 核，编译并行度 -p $JOBS"
ok "$(go version)"
ok "GOCACHE=$GOCACHE"

# ---------------------------------------------------------------- 2. 零依赖
step "[2/6] 依赖检查（必须是零外部依赖）"

MODS="$(go list -m all 2>&1)"
if [ "$MODS" = "aiapigo" ]; then
  ok "go.mod 只有 aiapigo，零外部依赖"
else
  red "  ✗ 依赖列表不是只有 aiapigo："
  echo "$MODS" | sed 's/^/      /'
  die "新增了外部依赖，会导致离线无法构建；确认要保留再手工放行"
fi

# ---------------------------------------------------------------- 3. 静态检查
step "[3/6] 静态检查（go vet / 模块依赖边界 / gofmt 提示）"

go vet -p "$JOBS" ./... || die "go vet 报错，先修掉再编译"
ok "go vet 通过"

# internal/* 反向依赖与循环依赖：规则见 docs/architecture/modules.md。
# 违规清单由脚本打印；失败即退出，不带着架构违规继续编译。
bash scripts/check-modules.sh || die "模块依赖边界违规（见上方清单与 docs/architecture/modules.md）"
ok "模块依赖边界通过"

# gofmt 只提示不阻塞：历史遗留格式差异较多，卡住它会让一键编译永远红。
UNFMT="$(gofmt -l $(git ls-files '*.go' 2>/dev/null) 2>/dev/null | wc -l || echo 0)"
if [ "$UNFMT" -eq 0 ]; then
  ok "gofmt 全部一致"
else
  gray "  · gofmt: $UNFMT 个文件格式不一致（不阻塞；要统一跑 gofmt -w）"
fi

# ---------------------------------------------------------------- 4. 前端体检
step "[4/6] 前端体检（URL 拼接 / window 挂载）"

if command -v node >/dev/null 2>&1; then
  for js in scripts/check-api-urls.js scripts/check-window-modules.js; do
    [ -f "$js" ] || continue
    node "$js" || die "$js 未通过"
  done
  ok "前端体检通过"
else
  gray "  · 没有 node，跳过前端体检"
fi

# ---------------------------------------------------------------- 5. 资源版本
step "[5/6] 静态资源版本号"

if [ "$DO_ASSETS" -eq 1 ]; then
  if [ "$CHECK" -eq 1 ]; then
    # --check 语义是「不动现有产物」，所以这里只核对、不改写 HTML。
    if bash scripts/bump-asset-version.sh --check; then
      ok "资源版本号已同步"
    else
      gray "  · 有页面引用旧版本号（--check 模式不改写；正常跑一次即可刷新）"
    fi
  else
    bash scripts/bump-asset-version.sh || die "刷新 ?v= 失败"
    # sed -i 是「写新文件再改名」，属主会变成当前用户。用 root 跑就会把页面
    # 变成 root:root，而服务以 www 运行 —— 页面直接 403，且只有那一页坏。
    if [ "$(id -u)" -eq 0 ]; then
      chown www:www *.html user/*.html yqapi/*.html static/*.html static/selfuse/*.html 2>/dev/null || \
        gray "  · 页面属主修正失败，请手工确认（应为 www:www）"

      # 新建的 js/css 同样是 root:root 600（写工具默认掩码），服务以 www 运行 → 403。
      # 2026-12-15 两次踩到：relay-credit-pkg.css、source-modal-density.css 都是
      # 「页面正常、唯独那块样式没生效」，排查时极像前端写错了。
      # 这里只修**不可被 www 读取**的文件，不动已有归属，避免 r 型大改。
      find static user yqapi -type f \( -name '*.js' -o -name '*.css' \) ! -perm -o=r 2>/dev/null \
        | while IFS= read -r f; do chown www:www "$f"; chmod 644 "$f"; done
    fi
  fi
else
  gray "  · 已指定 --no-assets，跳过"
fi

# ---------------------------------------------------------------- 6. 编译
step "[6/6] 编译（全核）"

STAMP="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
COMMIT="$(git rev-parse HEAD 2>/dev/null || echo unknown)"
LDFLAGS="-s -w -X aiapigo/internal/app.BuildStamp=$STAMP -X aiapigo/internal/app.BuildCommit=$COMMIT"

if [ "$CHECK" -eq 1 ]; then
  OUT="$(mktemp -t aiapigo-build-XXXXXX)"
else
  mkdir -p bin
  OUT="bin/.aiapigo.new.$$"
  TMP_OUT="$OUT"
fi

START="$(date +%s)"
go build -p "$JOBS" -trimpath -ldflags "$LDFLAGS" -o "$OUT" ./cmd/aiapigo
ELAPSED=$(( $(date +%s) - START ))

if [ "$CHECK" -eq 0 ]; then
  mv -f "$OUT" bin/aiapigo     # 原子替换：不会留下半截程序
  TMP_OUT=""
  chmod 755 bin/aiapigo
  # 服务以 www 运行，root 编出来的文件属主不对会导致面板重启后 403/起不来。
  if [ "$(id -u)" -eq 0 ]; then
    chown www:www bin/aiapigo 2>/dev/null || gray "  · 改属主失败（www 用户不存在？），请手工确认"
  fi
  OUT="bin/aiapigo"
fi

# ---------------------------------------------------------------- 结果
step "编译结果"

[ -x "$OUT" ] || die "产物不存在或不可执行: $OUT"
# 用字节数自己换算：du -h 在刚写完的文件上会读到 512 这类不准的值。
SIZE_BYTES="$(stat -c %s "$OUT" 2>/dev/null || echo 0)"
SIZE="$(awk -v b="$SIZE_BYTES" 'BEGIN{printf "%.1fMB", b/1048576}')"
LINK="$(file -b "$OUT" 2>/dev/null || echo 未知)"
ok "产物: $OUT（$SIZE，耗时 ${ELAPSED}s，-p $JOBS）"
ok "构建时间: $STAMP"
ok "提交:     ${COMMIT:0:8}"

case "$LINK" in
  *"statically linked"*) ok "静态链接（可跨机器/镜像直接运行）" ;;
  *"dynamically linked"*)
    gray "  · 动态链接：这是历史遗留形态，换机器可能缺 so 起不来"
    gray "    本次已显式 CGO_ENABLED=0，若仍动态说明有包强制依赖 cgo"
    ;;
  *) gray "  · 链接形态未知: $LINK" ;;
esac

echo
echo "注意：只编译，未重启。要让新代码生效，请在宝塔面板手动重启本项目。"
echo "     判断线上是不是旧程序：curl -s 'http://127.0.0.1:23188/api/admin?route=version'"
