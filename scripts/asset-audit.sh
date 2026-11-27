#!/bin/bash
# 静态资源完整性检查：该能访问的静态资源，是不是真的能访问。
#
# 与 security-audit.sh 的 [3] 互补：那边查「不该能访问的竟然能访问」（源码/密钥
# 被公网下载），这边查「该能访问的却访问不了」——返回 403 而不是 404。
#
# 为什么值得常驻一个检查：服务以 www 运行，而用 root 身份编辑/新建的文件
# （严格 umask 或编辑器原子写：先写 600 临时文件再 rename）会变成 root:root 600。
# 磁盘上明明存在，www 读不到 → 浏览器拿到 403。表现是「页面上某块功能凭空消失」，
# 控制台只有一串 403，不报 500、不影响其它页面，只有用到那个脚本的功能静默失效
# ——最难被发现的一类故障。实测两次，成因完全相同：
#   · 2026-11-22  source-modal-account-device.js 等 8 个（签到时间/设备身份失效）
#   · 2026-11-27  admin-logs 的 4 个脚本（日志页「请求载荷」对话视图打不开）
#
# 判据设计（别退回旧写法）：不用 `find ! -perm -o=r` 这类 o+r/o+x 位判断。
# 那套会误报——static/js 若是 www:www 750，属主 www 本就有 rwx、访问完全正常，
# 但 o+r 判「不可读」；也会漏报——目录少 x 时文件自身可能仍是 644，o+r 判通过
# 而实际全部 403。唯一准确的是「**以服务实际运行用户去试**」：su 到 RUNAS_USER
# 跑 test -r / test -x，得到内核视角的真实答案。
#
# 用法：
#   bash scripts/asset-audit.sh                  # 默认检查生产站点
#   GO_BASE=https://api.example.com bash scripts/asset-audit.sh
#   RUNAS_USER=www bash scripts/asset-audit.sh   # 指定服务运行用户
#   SKIP_HTTP=1 bash scripts/asset-audit.sh      # 只做磁盘检查
#
# 退出码：0 全部通过；1 存在故障（可直接接进 CI / 定时任务）
set -uo pipefail

BASE="${GO_BASE:-http://127.0.0.1:23188}"
SITE_ROOT="${SITE_ROOT:-/www/wwwroot/api.yiqion.cn}"
# 服务实际运行用户（宝塔下 Go 进程通常以 www 运行，见 run.sh 的 chown 提示）
RUNAS_USER="${RUNAS_USER:-www}"
SKIP_HTTP="${SKIP_HTTP:-0}"

PASS=0; FAIL=0
red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
gray()  { printf '\033[90m%s\033[0m\n' "$*"; }
ok()    { green "  ✓ $1"; PASS=$((PASS+1)); }
bad()   { red   "  ✗ $1"; FAIL=$((FAIL+1)); }
note()  { gray  "    $1"; }

# report_bad <标题> <路径...>：批量报故障，但**限条数**
#
# 为什么限条数：一个目录权限错会让其下几十上百个文件同时 403（实测
# static/js 变成 root:root 700 时一次刷出 200 行）。全量打印会把终端刷满、
# 把真正不同的其它故障顶出视野，反而降低排查效率。这里只列前 N 条并给出
# 总数与「如何看全部」的提示，剩下的交给下面的修复命令一次搞定。
REPORT_LIMIT=8
report_bad() {
  local title="$1"; shift
  local total=$#
  local shown=0
  for p in "$@"; do
    if [[ "$shown" -lt "$REPORT_LIMIT" ]]; then
      bad "$title: ${p#"$SITE_ROOT"/}"
      shown=$((shown + 1))
    fi
  done
  if [[ "$total" -gt "$REPORT_LIMIT" ]]; then
    note "…另有 $((total - REPORT_LIMIT)) 个同类问题未逐条列出（共 $total 个）"
  fi
  # 失败计数按**真实总数**累加，不是按打印条数——否则「满了会掩盖严重程度」
  FAIL=$((FAIL + total))
}

# 被检查的资源根（含根目录的几个单文件页面）
ASSET_ROOTS=("$SITE_ROOT/static" "$SITE_ROOT/user" "$SITE_ROOT/yqapi")
ASSET_PAGES=("$SITE_ROOT/index.html" "$SITE_ROOT/404.html" "$SITE_ROOT/pricing.html")

echo "=============================================="
echo " 静态资源完整性检查"
echo " 站点根: $SITE_ROOT"
echo " 运行用户: $RUNAS_USER"
echo " 目标: $BASE"
echo "=============================================="
echo

# ---------- 运行用户可用性（决定能否做精确判定）----------
# 权限判定统一走 scripts/lib-permcheck.sh（与 security-audit.sh 共用同一套判据）
# shellcheck source=scripts/lib-permcheck.sh
. "$(dirname "$0")/lib-permcheck.sh"
setup_runas
# 非 root 跑本脚本时无法切换身份，退化为按「属主+模式位」推断，必须显式告知
if [[ "$CAN_SU" -eq 0 ]]; then
  note "非 root 或用户 $RUNAS_USER 不存在：无法切换身份，改按权限位推断"
  note "（以 root 运行可获得精确判定；推断模式可能误报属主独有的权限）"
fi

# ---------- 1. 文件可读性 ----------
echo "[1] 文件可读性（以 $RUNAS_USER 身份）"
mapfile -t FILES < <(find "${ASSET_ROOTS[@]}" -type f 2>/dev/null)

UNREAD=()
[[ ${#FILES[@]} -gt 0 ]] && mapfile -t UNREAD < <(denied_paths r "${FILES[@]}")

if [[ ${#UNREAD[@]} -gt 0 ]]; then
  report_bad "静态文件不可读（浏览器会拿到 403）" "${UNREAD[@]}"
  note "修复：chmod 644 <上述文件> && chown $RUNAS_USER:$RUNAS_USER <上述文件>"
else
  ok "${#FILES[@]} 个静态文件对 $RUNAS_USER 均可读"
fi

# ---------- 2. 目录可进入性 ----------
#
# 单独查目录：目录少 x 时其下所有文件都 403，而文件自身权限位可能完全正常，
# 只查文件会漏掉整棵子树。
echo
echo "[2] 目录可进入性"
mapfile -t DIRS < <(find "${ASSET_ROOTS[@]}" -type d 2>/dev/null)

NODIR=()
[[ ${#DIRS[@]} -gt 0 ]] && mapfile -t NODIR < <(denied_paths x "${DIRS[@]}")

if [[ ${#NODIR[@]} -gt 0 ]]; then
  report_bad "目录不可进入（其下静态资源全部 403）" "${NODIR[@]}"
  note "修复：chmod 755 <上述目录>"
else
  ok "${#DIRS[@]} 个目录对 $RUNAS_USER 均可进入"
fi

# ---------- 3. 真实 HTTP 抽查 ----------
#
# 磁盘可读 ≠ 可访问：static.go 还会按 blockedFiles/blockedPrefixes 拦截，
# 路径归一与 MIME 也可能出问题。只有实际发一次请求才算数。
# 只查 HTML 里**实际引用**的 js/css——没人引用的孤儿文件 403 不影响任何
# 功能，报出来只是噪音。
echo
echo "[3] HTTP 可达性（HTML 实际引用的 js/css）"
if [[ "$SKIP_HTTP" == "1" ]]; then
  note "已按 SKIP_HTTP=1 跳过"
elif ! curl -s -o /dev/null -m 5 "$BASE/healthz" 2>/dev/null; then
  # 服务不可达时整段跳过：否则一次网络故障会刷出上百条误报，
  # 把真正的问题淹掉。
  note "跳过：$BASE 不可达（仅做了磁盘检查）"
else
  mapfile -t REFS < <(cat "${ASSET_PAGES[@]}" "${ASSET_ROOTS[2]}"/*.html \
    "${ASSET_ROOTS[1]}"/*.html 2>/dev/null \
    | grep -oE '/static/[^"?]+\.(js|css)' | sort -u)

  HTTP_BAD_PATHS=()
  for p in "${REFS[@]}"; do
    [[ -z "$p" ]] && continue
    code=$(curl -s -o /dev/null -w '%{http_code}' -m 10 "$BASE$p" 2>/dev/null)
    if [[ "$code" != "200" ]]; then
      HTTP_BAD_PATHS+=("$p (HTTP $code)")
    fi
  done
  if [[ ${#REFS[@]} -eq 0 ]]; then
    note "未从 HTML 中解析到静态资源引用（选择器可能需更新）"
  elif [[ ${#HTTP_BAD_PATHS[@]} -eq 0 ]]; then
    ok "${#REFS[@]} 个被引用的静态资源全部 HTTP 200"
  else
    # 同样限条数：整目录 403 时这里会命中全部引用
    shown=0
    for p in "${HTTP_BAD_PATHS[@]}"; do
      if [[ "$shown" -lt "$REPORT_LIMIT" ]]; then
        bad "被引用的静态资源不可访问: $p"
        shown=$((shown + 1))
      fi
    done
    if [[ ${#HTTP_BAD_PATHS[@]} -gt "$REPORT_LIMIT" ]]; then
      note "…另有 $((${#HTTP_BAD_PATHS[@]} - REPORT_LIMIT)) 个同类问题未逐条列出（共 ${#HTTP_BAD_PATHS[@]} 个）"
    fi
    note "提示：若大量文件同时 403，先看上面 [1]/[2] 的目录与文件权限"
    FAIL=$((FAIL + ${#HTTP_BAD_PATHS[@]}))
  fi
fi

# ---------- 4. 属主归一提示（不算失败）----------
#
# 属主不是运行用户但权限够用时，访问是正常的，所以不算故障；但它是
# 「下次被覆盖成 600 就变 403」的隐患来源，值得顺手归一。
echo
echo "[4] 属主归一提示"
OWNER_N=$(find "${ASSET_ROOTS[@]}" -type f ! -user "$RUNAS_USER" 2>/dev/null | wc -l)
if [[ "$OWNER_N" -gt 0 ]]; then
  note "$OWNER_N 个静态文件属主不是 $RUNAS_USER（当前可读；一旦被覆盖成 600 就 403）"
  note "归一：chown -R $RUNAS_USER:$RUNAS_USER ${ASSET_ROOTS[*]}"
else
  ok "全部静态文件属主均为 $RUNAS_USER"
fi

echo
echo "=============================================="
if [[ "$FAIL" -eq 0 ]]; then
  green " 全部通过（$PASS 项）"
else
  red   " 通过 $PASS 项，失败 $FAIL 项"
fi
echo "=============================================="

exit $(( FAIL > 0 ? 1 : 0 ))
