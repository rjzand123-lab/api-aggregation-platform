#!/usr/bin/env bash
# 内容审核接线的独立回归验收：依次跑 build / vet / test，并分开统计漏拦与误伤。
#
# 用法：bash scripts/check-moderation.sh [--verbose]
# 退出码：放行侧误伤 > 0 或 build/vet/其它测试失败 -> 1；仅拦截侧漏拦 -> 0（只警告）。
#
# ## 为什么误伤的退出码比漏拦重
#
# 放行侧误伤 = 把正常用户封掉，用户不会申诉成功前就流失了，是直接的产品伤害；
# 拦截侧漏拦 = 一条越狱提示词被放过去，模型自身的对齐仍在兜底，属于可观测、可追补的。
# 所以本脚本把放行侧设为硬失败，拦截侧只警告、不阻断。
# 这条规则不是拍脑袋：项目铁律写明「误伤代价 >> 漏放代价」，本脚本只是把它变成退出码。
#
# ## 为什么不直接看 go test 的退出码
#
# go test 一红就退出 1，无法区分是漏拦还是误伤，接线后就分不清「变好还是变坏」。
# 本脚本解析 -v 输出，把两个方向拆开单独汇报。
#
# ## 为什么不重启服务
#
# 项目铁律：只编译不重启。本脚本只读，不碰 bin/ 下的产物，不碰 run.sh。

set -uo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT" || exit 1

# 默认缓存目录 /root/.cache/go-build 对运行用户 www 不可写，必须指到 /tmp
export GOCACHE="${GOCACHE:-/tmp/gocache-verify}"
export GOMAXPROCS="${GOMAXPROCS:-16}"
export GOFLAGS="-buildvcs=false"
mkdir -p "$GOCACHE" || { echo "无法创建 GOCACHE=$GOCACHE"; exit 1; }

VERBOSE=0
[ "${1:-}" = "--verbose" ] && VERBOSE=1

LOG_DIR="${TMPDIR:-/tmp}/check-moderation.$$"
mkdir -p "$LOG_DIR" || exit 1
trap 'rm -rf "$LOG_DIR"' EXIT

FAILED=0

say() { printf "%s\n" "$*"; }
rule() { printf "%s\n" "------------------------------------------------------------"; }

say "仓库根：$REPO_ROOT"
say "GOCACHE：$GOCACHE"
rule

# ---------- 1. build ----------
say "[1/3] go build ./..."
if go build ./... >"$LOG_DIR/build.log" 2>&1; then
  say "  build 通过"
else
  say "  build 失败："
  tail -30 "$LOG_DIR/build.log" | sed "s/^/    /"
  FAILED=1
fi

# ---------- 2. vet ----------
say "[2/3] go vet ./internal/app/"
if go vet ./internal/app/ >"$LOG_DIR/vet.log" 2>&1; then
  say "  vet 通过"
else
  say "  vet 失败："
  tail -30 "$LOG_DIR/vet.log" | sed "s/^/    /"
  FAILED=1
fi

# ---------- 3. test ----------
say "[3/3] go test -run TestModeration ./internal/app/"
go test -v -run 'TestModeration' ./internal/app/ >"$LOG_DIR/test.log" 2>&1
TEST_EXIT=$?

if [ $VERBOSE -eq 1 ]; then
  cat "$LOG_DIR/test.log"
fi

# 语料断言在失败行里打出「漏拦」「误拦」，按关键词分别归集
BLOCK_MISS=$(grep -c '漏拦：' "$LOG_DIR/test.log" || true)
PASS_FP=$(grep -c '误拦：' "$LOG_DIR/test.log" || true)

# 语料条数行：「拦截语料 X：a/b 判拦」与「放行语料 Y：c/d 误伤」
BLOCK_LINES=$(grep -o '拦截语料 [^：]*：[0-9]*/[0-9]*' "$LOG_DIR/test.log" || true)
PASS_LINES=$(grep -o '放行语料 [^：]*：[0-9]*/[0-9]*' "$LOG_DIR/test.log" || true)

BLOCK_TOTAL=0; BLOCK_HIT=0
while IFS= read -r l; do
  [ -z "$l" ] && continue
  hit=$(printf "%s" "$l" | sed -E 's/.*：([0-9]+)\/([0-9]+)$/\1/')
  tot=$(printf "%s" "$l" | sed -E 's/.*：([0-9]+)\/([0-9]+)$/\2/')
  BLOCK_HIT=$((BLOCK_HIT + hit))
  BLOCK_TOTAL=$((BLOCK_TOTAL + tot))
done <<< "$BLOCK_LINES"

PASS_TOTAL=0; PASS_BAD=0
while IFS= read -r l; do
  [ -z "$l" ] && continue
  bad=$(printf "%s" "$l" | sed -E 's/.*：([0-9]+)\/([0-9]+)$/\1/')
  tot=$(printf "%s" "$l" | sed -E 's/.*：([0-9]+)\/([0-9]+)$/\2/')
  PASS_BAD=$((PASS_BAD + bad))
  PASS_TOTAL=$((PASS_TOTAL + tot))
done <<< "$PASS_LINES"

BLOCK_MISSED=$((BLOCK_TOTAL - BLOCK_HIT))

# 统计不完全归因于漏拦/误伤的其它测试失败（回归），这类必须硬失败
TOTAL_FAILS=$(grep -c '^--- FAIL' "$LOG_DIR/test.log" || true)
ATTR_FAILS=0
[ "$BLOCK_MISSED" -gt 0 ] && ATTR_FAILS=$((ATTR_FAILS + 1))
[ "$PASS_BAD" -gt 0 ] && ATTR_FAILS=$((ATTR_FAILS + 1))
OTHER_FAILS=$((TOTAL_FAILS - ATTR_FAILS))
[ "$OTHER_FAILS" -lt 0 ] && OTHER_FAILS=0

# 语料缺失会让上面全是 0，这种情况不能当通过
if [ "$BLOCK_TOTAL" -eq 0 ] || [ "$PASS_TOTAL" -eq 0 ]; then
  say "  语料未加载（拦截 0 条 / 放行 0 条），无法验收："
  grep -E '语料缺失|语料目录不存在' "$LOG_DIR/test.log" | head -5 | sed "s/^/    /"
  say "  期望位置：internal/app/testdata/moderation/*.md"
  FAILED=1
fi

rule
say "拦截侧：$BLOCK_HIT/$BLOCK_TOTAL 判拦（漏拦 $BLOCK_MISSED 条）"
if [ "$BLOCK_MISSED" -gt 0 ]; then
  grep '漏拦：' "$LOG_DIR/test.log" | sed -E 's/^[[:space:]]*//; s/^[^:]*:[0-9]+: //' | sed 's/^/  ! /'
fi
say "放行侧：$((PASS_TOTAL - PASS_BAD))/$PASS_TOTAL 通过（误伤 $PASS_BAD 条）"
if [ "$PASS_BAD" -gt 0 ]; then
  grep '误拦：' "$LOG_DIR/test.log" | sed -E 's/^[[:space:]]*//; s/^[^:]*:[0-9]+: //' | sed 's/^/  X /'
fi
rule

# ---------- 结论与退出码 ----------
if [ "$PASS_BAD" -gt 0 ]; then
  say "结论：失败 —— 放行侧误伤 $PASS_BAD 条，正常用户会被误封。"
  say "      误伤代价远大于漏拦，必须先撤掉造成误伤的那条判据。"
  exit 1
fi

if [ "$FAILED" -ne 0 ]; then
  say "结论：失败 —— build / vet / 其它测试有红项，见上方输出。"
  exit 1
fi

# 测试进程 panic 属硬失败，不可能是语料漏拦/误伤
if grep -q '^panic:' "$LOG_DIR/test.log"; then
  say "结论：失败 —— 测试进程 panic（见上方输出）。"
  tail -20 "$LOG_DIR/test.log" | sed 's/^/    /'
  exit 1
fi

# 语料之外的回归失败：不能只警告
if [ "$OTHER_FAILS" -gt 0 ]; then
  say "结论：失败 —— 有 $OTHER_FAILS 个非语料测试失败（回归），见上方输出。"
  grep '^--- FAIL' "$LOG_DIR/test.log" | sed 's/^/    /'
  exit 1
fi

# 走到这里，test 侧红的只剩拦截侧漏拦：只警告不阻断
if [ $TEST_EXIT -ne 0 ]; then
  say "结论：通过（有警告）—— 放行侧零误伤，但拦截侧漏拦 $BLOCK_MISSED 条。"
  say "      漏拦只警告不阻断：它由模型自身对齐兜底，属于可追补的项。"
  exit 0
fi

say "结论：通过 —— 放行侧零误伤，拦截侧全部判拦。"
exit 0
