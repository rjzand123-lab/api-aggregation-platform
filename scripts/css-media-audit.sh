#!/usr/bin/env bash
# css-media-audit.sh —— 查 CSS 媒体查询里的规则冲突
#
# ## 为什么需要这个脚本
#
# 2026-12-05 移动端适配时，同一选择器在两个文件的 @media 块里各写了一个值
# （.container / .maintop / .row-actions），靠加载顺序决定谁生效。
# 代码里留着两个值，下次改的人不知道哪个是真的。
#
# 靠肉眼扫 4000+ 行 CSS 不现实，靠 grep 选择器名也不够——
# **@media 块内的规则是缩进的**，只写 "^\\.container" 会漏掉全部块内规则，
# 得到「没有冲突」的假结论。本脚本用 Python 解析块体，不会漏。
#
# ## 判据
#
#   同一选择器、同一属性、在多个 @media 块里出现 → 冲突（后者胜，值不同更危险）
#   同一选择器、不同属性                    → 互补，可共存
#
# ## 用法
#
#   bash scripts/css-media-audit.sh              # 全量审计
#   bash scripts/css-media-audit.sh --mobile     # 只看 mobile*.css 与旧文件的交叉
#
# 退出码：0 = 无冲突；1 = 有冲突
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

ONLY_MOBILE=0
[ "${1:-}" = "--mobile" ] && ONLY_MOBILE=1

python3 - "$ONLY_MOBILE" <<'PY'
import re, sys, glob, collections

only_mobile = sys.argv[1] == '1'

def strip_comments(css):
    """剥离 /* ... */ 注释。

    ## 为什么必须先剥（2026-12-05 实测踩到）

    注释里常写示例代码，例如 mobile.css 里就有：
        /* admin-components.css 的 @media 里已有
               .container { padding: 18px 14px 30px } */

    不剥注释时，正则会把注释里的示例当成真规则解析，同时把真正的
    规则的选择器名污染成「注释+选择器」的混合串 —— 结果是
    **真冲突检测不到、假冲突冒出来**。第一版脚本因此把
    .container 的三处定义全部漏掉，还输出了「无冲突」的假结论。

    正则用非贪婪 + DOTALL：注释不嵌套，这个匹配足够。
    """
    return re.sub(r'/\*.*?\*/', '', css, flags=re.S)

def media_rules(path):
    """返回 [(断点, 选择器, {属性: 值})]，只取 @media 块内的规则

    ## 为什么要把断点带出来（2026-12-05 修正）

    第一版只按「选择器+属性」判冲突，把这种**正确的阶梯式降级**
    误报成冲突：

        @media (max-width: 920px) { .grid-feat { columns: repeat(2,1fr) } }
        @media (max-width: 680px) { .grid-feat { columns: 1fr } }

    这是「920px 降 2 列、680px 降 1 列」，完全正确——两条规则生效区间
    不同（≤680 时后者覆盖前者，是**有意的**）。

    所以冲突判据必须加上「同一断点」这个条件。不同断点的同属性
    定义是**正常的分级适配**，不是冲突。
    """
    s = strip_comments(open(path, encoding='utf-8').read())
    out = []
    for m in re.finditer(r'@media([^{]*)\{', s):
        cond = ' '.join(m.group(1).split())
        start = m.end(); depth = 1; i = start
        while i < len(s) and depth:
            if s[i] == '{': depth += 1
            elif s[i] == '}': depth -= 1
            i += 1
        body = s[start:i-1]
        for rm in re.finditer(r'([^{}]+)\{([^{}]*)\}', body):
            sel = ' '.join(rm.group(1).split())
            decls = {}
            for d in rm.group(2).split(';'):
                if ':' in d:
                    k, v = d.split(':', 1)
                    decls[k.strip()] = ' '.join(v.split())
            if sel and decls:
                out.append((cond, sel, decls))
    return out

files = sorted(glob.glob('static/css/*.css'))
if only_mobile:
    files = [f for f in files if '/mobile' in f or 'responsive' in f]

# (断点, 选择器) -> 属性 -> [(文件, 值)]
table = collections.defaultdict(lambda: collections.defaultdict(list))
for f in files:
    for cond, sel, decls in media_rules(f):
        for prop, val in decls.items():
            table[(cond, sel)][prop].append((f, val))

# 白名单：这些重复是**合理的**，不算冲突
#
#   * 系列 + prefers-reduced-motion  —— 每个页面独立加载自己的 CSS，
#     各自的「减少动效」兜底规则互不影响（不同页面不会同时加载）。
#     要求它们共用一个文件反而会让每个页面都多一次请求。
# 判据：选择器里含 '*'（通配）且属性是动效时长 → 视为「减少动效」兜底，放行。
# 不按完整选择器字符串匹配，因为写法多样（"*"、"*, *::before, *::after" 等）。
ALLOW_PROPS = {'transition-duration', 'animation-duration'}

def allowed(sel, prop):
    return prop in ALLOW_PROPS and '*' in sel

conflicts = 0
for (cond, sel) in sorted(table):
    for prop in sorted(table[(cond, sel)]):
        entries = table[(cond, sel)][prop]
        if len(entries) < 2:
            continue
        if allowed(sel, prop):
            continue          # 白名单：减少动效兜底，合理重复
        values = {v for _, v in entries}
        if len(values) < 2:
            continue          # 同值重复无害（如两个文件都写 1fr），跳过
        # ## 判据：同断点 + 同选择器 + 同属性 + **值不同** = 冲突
        #
        # 注意这里**不要求跨文件**。同一文件内同断点写两遍不同值
        # 同样是问题（后者覆盖前者，代码里留着两个值）。
        # 第一版加了 len(files_set) < 2 就跳过，导致「自己文件内
        # 追加一条覆盖规则」这种真冲突被漏掉 —— 反向测试时发现的。
        conflicts += 1
        print(f"[冲突] {sel}  {{ {prop} }}  @media {cond}  —— 值不同")
        for f, v in entries:
            print(f"         {f}: {v}")
        print()

print(f"共 {conflicts} 处跨文件重复定义" if conflicts else "✓ 无跨文件媒体查询冲突")
sys.exit(1 if conflicts else 0)
PY