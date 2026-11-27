#!/bin/bash
# 权限判定库：以「服务实际运行用户」的视角判断路径可读/可进入。
#
# 由 scripts/asset-audit.sh 与 security-audit.sh 共用（source 引入，不单独执行）。
#
# 为什么不用 `find ! -perm -o=r` 这类 o+r/o+x 位判断：
#   · 会误报——文件 www:www 600 时属主本就有 rw，服务访问完全正常，
#     但 o+r 判「不可读」（实测：static/js 若是 www:www 750，访问正常却误报）
#   · 会漏报——目录少 x 时其下文件自身可能仍是 644，o+r 判通过而实际全部 403
# 唯一准确的是「以运行用户去试」：su 到该用户跑 test -r / test -x，
# 得到的就是内核视角的真实答案（组权限、ACL 一并生效）。
#
# 调用方需先设置 RUNAS_USER，再调用 setup_runas / denied_paths。

# setup_runas：检测能否以 RUNAS_USER 身份执行，结果写入 CAN_SU（1=精确模式）
#
# 非 root 时 su 需要密码，无法切换身份 → 退化为位推断（CAN_SU=0）。
# 调用方应据 CAN_SU 提示用户「当前是推断模式」，避免误报被当成真故障。
setup_runas() {
  CAN_SU=0
  [[ "$(id -u)" -eq 0 ]] || return 0
  id "$RUNAS_USER" >/dev/null 2>&1 || return 0
  if su -s /bin/sh "$RUNAS_USER" -c 'exit 0' >/dev/null 2>&1; then
    CAN_SU=1
  fi
  return 0
}

# can_access_batch <r|x> <路径...>：精确模式，输出其中不可访问的路径
#
# 一次 su 批量判定（避免逐文件 fork 上千次——257 个文件逐个 su 会慢到不可用）。
can_access_batch() {
  local flag="$1"; shift
  printf '%s\n' "$@" | su -s /bin/sh "$RUNAS_USER" -c \
    "while IFS= read -r p; do [ -$flag \"\$p\" ] || printf '%s\n' \"\$p\"; done"
}

# degrade_denied <r|x> <路径...>：降级模式（无法 su）的判定
#
# 属主就是运行用户时用 test -r/-x（本脚本的权限即等价）；否则看 other 位。
# 这只是近似：组权限与 ACL 无法准确体现，故依赖方必须提示「推断模式」。
degrade_denied() {
  local flag="$1"; shift
  local p owner perm
  for p in "$@"; do
    owner=$(stat -c '%U' "$p" 2>/dev/null)
    if [[ "$owner" == "$RUNAS_USER" ]]; then
      # 用 test 而不是 [[ -"$flag" ]]：后者在 bash 里不合法（运算符不能拼接）
      test -"$flag" "$p" || printf '%s\n' "$p"
    else
      perm=$(stat -c '%A' "$p" 2>/dev/null)
      [[ "${perm: -3:1}" == "$flag" ]] || printf '%s\n' "$p"
    fi
  done
}

# denied_paths <r|x> <路径...>：统一入口，精确模式优先，否则降级
denied_paths() {
  if [[ "${CAN_SU:-0}" -eq 1 ]]; then
    can_access_batch "$@"
  else
    degrade_denied "$@"
  fi
}
