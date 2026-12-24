#!/usr/bin/env bash
# 模块依赖边界检查：扫描 internal/* 的 Go import，违规时打印清单并以 1 退出。
#
# ## 规则（与 docs/architecture/modules.md 保持一致）
#
#   - internal/httpsrv  可依赖 internal/app（HTTP 接入层 → 业务域）；
#   - internal/app（含子包）不得依赖 internal/httpsrv、internal/install；
#   - internal/config、mydb、redisclient、risk、password、observability
#     不得依赖 internal/app、internal/httpsrv、internal/install；
#   - internal/install 不得依赖 internal/httpsrv；
#   - 已登记例外：internal/install -> internal/app（见 docs/architecture/modules.md
#     「例外登记」，待密码策略校验迁到 internal/password 后消除）；
#   - 任意 internal 包之间不得形成 import 环。
#
# 退出码：0 合规；1 发现违规或循环依赖；2 运行环境缺 python3。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

if ! command -v python3 >/dev/null 2>&1; then
  echo "check-modules: 缺少 python3，无法执行模块依赖边界检查" >&2
  exit 2
fi

python3 - "$ROOT" <<'PY'
import os
import re
import sys

root = sys.argv[1]
prefix = "aiapigo/internal/"

# 每个内部顶层包允许依赖的内部层（空集合＝不限制，但仍有循环依赖检查）
FORBIDDEN = {
    "app": {"httpsrv", "install"},
    "httpsrv": set(),
    "config": {"app", "httpsrv", "install"},
    "mydb": {"app", "httpsrv", "install"},
    "redisclient": {"app", "httpsrv", "install"},
    "risk": {"app", "httpsrv", "install"},
    "password": {"app", "httpsrv", "install"},
    "observability": {"app", "httpsrv", "install"},
    "install": {"httpsrv", "app"},
}

# 已登记豁免（source_layer, target_layer），理由见 docs/architecture/modules.md
ALLOWED = {
    ("install", "app"): "install 是安装组装层，复用 app.RegisterValidatePassword；待该纯校验下沉到 password 包后消除",
}

REASON = {
    "app": "app 是业务核心，不得依赖 HTTP 接入层 httpsrv 或安装层 install",
    "config": "config 是配置底层，不得反向依赖 app/httpsrv/install",
    "mydb": "mydb 是数据库驱动底层，不得反向依赖 app/httpsrv/install",
    "redisclient": "redisclient 是缓存驱动底层，不得反向依赖 app/httpsrv/install",
    "risk": "risk 是内容风控支撑包，不得反向依赖 app/httpsrv/install",
    "password": "password 是密码算法支撑包，不得反向依赖 app/httpsrv/install",
    "observability": "observability 是日志/Request ID 横切支撑包，不得反向依赖 app/httpsrv/install",
    "install": "install 安装层不得依赖 HTTP 接入层 httpsrv",
}


def strip_comments(src):
    """去掉块注释并保持行号不变；行注释在逐行解析时去掉。"""
    return re.sub(
        r"/\*.*?\*/",
        lambda m: "\n" * m.group(0).count("\n"),
        src,
        flags=re.S,
    )


def parse_imports(src):
    """返回 [(行号, import_path)]，只解析真正的 import 语句。"""
    src = strip_comments(src)
    out = []
    in_block = False
    for lineno, raw in enumerate(src.splitlines(), 1):
        line = raw.split("//", 1)[0].strip()
        if not line:
            continue
        if in_block:
            if line.startswith(")"):
                in_block = False
                continue
            m = re.search(r'"([^"]+)"', line)
            if m:
                out.append((lineno, m.group(1)))
            continue
        if re.match(r"^import\s*\(", line):
            in_block = ")" not in line
            rest = line.split("(", 1)[1]
            for m in re.finditer(r'"([^"]+)"', rest):
                out.append((lineno, m.group(1)))
            continue
        m = re.match(r'^import\s+(?:[._A-Za-z][A-Za-z0-9_]*\s+)?"([^"]+)"', line)
        if m:
            out.append((lineno, m.group(1)))
    return out


def scan_files():
    """扫描 internal 下所有非 testdata 的 .go 文件。"""
    files = []
    internal = os.path.join(root, "internal")
    if not os.path.isdir(internal):
        return files
    for top in sorted(os.listdir(internal)):
        topdir = os.path.join(internal, top)
        if not os.path.isdir(topdir) or top.startswith("."):
            continue
        for dirpath, dirnames, filenames in os.walk(topdir):
            dirnames[:] = sorted(d for d in dirnames if d not in ("testdata", "vendor", ".git"))
            for name in sorted(filenames):
                if name.endswith(".go"):
                    files.append(os.path.join(dirpath, name))
    return files


def pkg_path_for(file_path):
    rel_dir = os.path.relpath(os.path.dirname(file_path), os.path.join(root, "internal"))
    return prefix + rel_dir.replace(os.sep, "/")


def layer_of_pkg(pkg_path):
    rest = pkg_path[len(prefix):]
    return rest.split("/", 1)[0]


files = scan_files()
violations = []
exemptions = []
edges = {}
scanned_pkgs = set()
for f in files:
    scanned_pkgs.add(pkg_path_for(f))

for path in files:
    rel = os.path.relpath(path, root)
    try:
        with open(path, encoding="utf-8") as fh:
            src = fh.read()
    except UnicodeDecodeError:
        with open(path, encoding="utf-8", errors="replace") as fh:
            src = fh.read()
    src_pkg = pkg_path_for(path)
    src_layer = layer_of_pkg(src_pkg)
    for lineno, imp in parse_imports(src):
        if not imp.startswith(prefix):
            continue
        target_pkg = imp
        target_layer = layer_of_pkg(target_pkg)
        if target_pkg in scanned_pkgs:
            edges.setdefault(src_pkg, set()).add(target_pkg)
        if target_layer in FORBIDDEN.get(src_layer, set()):
            if (src_layer, target_layer) in ALLOWED:
                exemptions.append((rel, lineno, imp, ALLOWED[(src_layer, target_layer)]))
                continue
            reason = REASON.get(src_layer, f"{src_layer} 不得依赖 {target_layer}")
            violations.append(f"违规: {rel}:{lineno} 导入 {imp}（{reason}）")

# 循环依赖检测（DFS）
cycles = []
state = {}


def dfs(node, stack):
    state[node] = 1
    stack.append(node)
    for nxt in sorted(edges.get(node, ())):
        if state.get(nxt, 0) == 0:
            dfs(nxt, stack)
        elif state.get(nxt, 0) == 1:
            i = stack.index(nxt)
            cycles.append(" -> ".join(stack[i:] + [nxt]))
    stack.pop()
    state[node] = 2


for pkg in sorted(edges):
    if state.get(pkg, 0) == 0:
        dfs(pkg, [])

print(f"扫描 internal/ 下 {len(scanned_pkgs)} 个 Go 包、{len(files)} 个文件；规则见 docs/architecture/modules.md")
for rel, lineno, imp, why in exemptions:
    print(f"豁免（已登记，不阻断）: {rel}:{lineno} 导入 {imp} —— {why}")

if cycles:
    for c in cycles:
        print(f"违规: 内部包循环依赖 {c}")
if violations:
    for v in violations:
        print(v)

if violations or cycles:
    print(f"结果: 不通过（违规 {len(violations)} 项，循环依赖 {len(cycles)} 项）")
    sys.exit(1)

print("结果: 通过（未发现模块依赖边界违规）")
PY
