#!/bin/bash
# 把 HTML 里引用的本地 JS 版本号刷成该 JS 内容的短哈希。
#
# ## 为什么不用「递增数字」
#
# 数字版本号靠人记得改，而人一定会忘：商品功能上线时
# user-wallet.js 改了、?v=12 没动，浏览器缓存旧版 → 用户端整块
# 「购买商品」消失，排查了两轮才定位到缓存。
#
# 用内容哈希就没有「忘记」这个失败模式：文件内容变了，哈希就变，
# URL 就变，缓存自动失效。内容没变则版本号不动，缓存仍然有效。
#
# ## 用法
#
#   bash scripts/bump-asset-version.sh          # 改写所有 HTML
#   bash scripts/bump-asset-version.sh --check  # 只检查，有漂移则退出码 1
#
# ## 只处理本地 /static/js/*.js
#
# 外部 CDN 一律不碰（本项目禁止外链），带 http(s):// 的 src 直接跳过。

set -u
cd "$(dirname "$0")/.." || exit 1

CHECK=0
[ "${1:-}" = "--check" ] && CHECK=1

drift=0
changed=0

for html in user/*.html yqapi/*.html; do
  [ -f "$html" ] || continue
  # 收集本页引用的本地 js
  refs=$(grep -o '/static/js/[A-Za-z0-9_-]*\.js' "$html" 2>/dev/null | sort -u)
  [ -n "$refs" ] || continue

  new_html="$html"
  while IFS= read -r path; do
    [ -n "$path" ] || continue
    f=".${path}"
    [ -f "$f" ] || continue
    # 内容短哈希（sha1 前 8 位）
    h=$(sha1sum "$f" | cut -c1-8)
    # 替换该文件在 HTML 里的 v=xxx（有则换，无则补）
    # grep -c 在无匹配时退出码为 1，且某些版本会输出 "0" 后仍非零退出，
    # 用 wc -l 更稳（永远输出一个整数）。
    before=$(grep -o "${path}?v=" "$html" 2>/dev/null | wc -l)
    if [ "$before" -gt 0 ]; then
      # 已有版本号：若与哈希不同则更新
      cur=$(grep -o "${path}?v=[A-Za-z0-9._-]*" "$html" | head -1 | sed 's|.*?v=||')
      if [ "$cur" != "$h" ]; then
        if [ "$CHECK" -eq 1 ]; then
          echo "DRIFT $html -> ${path} (v=$cur, 应为 $h)"
          drift=1
        else
          sed -i "s|${path}?v=[A-Za-z0-9._-]*|${path}?v=$h|g" "$html"
          changed=1
        fi
      fi
    else
      # 没有版本号：补上（避免首次部署时无缓存键）
      if [ "$CHECK" -eq 1 ]; then
        echo "DRIFT $html -> ${path} (无版本号，应为 $h)"
        drift=1
      else
        sed -i "s|${path}\"|${path}?v=$h\"|g" "$html"
        changed=1
      fi
    fi
  done <<< "$refs"
done

if [ "$CHECK" -eq 1 ]; then
  [ "$drift" -eq 0 ] && echo "✓ 所有静态资源版本号已同步"
  exit "$drift"
fi

[ "$changed" -eq 1 ] && echo "✓ 已刷新静态资源版本号" || echo "✓ 无需改动"
