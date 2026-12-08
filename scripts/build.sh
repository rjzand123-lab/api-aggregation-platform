#!/usr/bin/env bash
# 编译并注入构建身份（2026-12-08）
#
# ## 为什么需要这个脚本
#
# 用户反复遇到「未知接口」，而根因几乎总是**服务还跑着旧程序**：
# 页面文件直接从磁盘读，所以新页面立刻能看到；接口清单编在程序里，
# 不重启就永远是旧的。于是症状特别迷惑——「页面是新的，接口说未知」。
#
# 程序里已经会把构建身份写进响应头、启动日志和一个只读探针
# （/api/admin.php?route=version）。这个脚本负责**把编译时刻真正注进去**，
# 否则程序只能回退到 git 信息，而没有 git 的部署环境下会显示「未知」。
#
# ## 用法
#
#   bash scripts/build.sh          # 编译到 bin/aiapigo
#   bash scripts/build.sh --check  # 只编译到临时路径，不覆盖
#
# ## 为什么不在这里重启
#
# 项目铁律：只编译，不重启。重启由用户在宝塔面板手动点。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

OUT="bin/aiapigo"
if [ "${1:-}" = "--check" ]; then
  OUT="$(mktemp -t aiapigo-build-XXXXXX)"
fi

STAMP="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
COMMIT="$(git rev-parse HEAD 2>/dev/null || echo unknown)"

# -s -w 去掉符号表与调试信息（体积约减 30%）。
# -X 注入构建身份：程序启动时会打印，并出现在 /api/admin.php?route=version。
GOCACHE="${GOCACHE:-/tmp/gocache-aiapigo}" \
  go build -trimpath \
    -ldflags "-s -w -X aiapigo/internal/app.BuildStamp=$STAMP -X aiapigo/internal/app.BuildCommit=$COMMIT" \
    -o "$OUT" ./cmd/aiapigo

echo "编译完成: $OUT"
echo "  构建时间: $STAMP"
echo "  提交:     ${COMMIT:0:8}"
echo
echo "注意：只编译，未重启。要让新接口生效，请在宝塔面板手动重启本项目。"
