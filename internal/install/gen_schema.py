#!/usr/bin/env python3
"""从生产库的 SHOW CREATE TABLE 重新生成 internal/install/schema_gen.go。

为什么用脚本而不是手写：手写 DDL 必然与实际结构漂移。实测教训——早期手写的
rate_counters 猜测为 (id, bucket, window_start, counter)，而真实结构是
(ckey, period, count)，字段名与主键全错。

用法：
    python3 internal/install/gen_schema.py <db_user> <db_pass> <db_name>

生成后必须用「重建表 → 逐表 diff 结构」的方式验证（见 README.md）。
"""
import json
import re
import subprocess
import sys

# 建表顺序固定，便于 diff 比对。本库不使用外键，顺序不影响正确性。
TABLES = [
    "users", "admins", "client_keys", "api_sources", "source_keys",
    "request_logs", "settings", "balance_logs", "model_meta", "model_catalog",
    "model_aliases", "price_rules", "redeem_codes", "relay_account_state",
    "user_checkins", "user_registrations", "usage_totals", "rate_counters",
    "request_payload_parts", "abilities",
    "providers", "model_definitions", "model_versions", "upstream_models",
    "model_alias_bindings", "model_capability_snapshots", "model_price_versions",
    "circuit_breaker_state", "dispatch_decisions", "session_bindings", "health_checks",
    "token_estimators", "model_capabilities", "raw_requests",
]

OUT = "internal/install/schema_gen.go"


def show_create(user: str, pwd: str, db: str, table: str) -> str:
    """取单表 DDL。注意 mysql -B 会把真实换行转义成字面 \\n，必须还原。"""
    r = subprocess.run(
        ["mysql", f"-u{user}", f"-p{pwd}", db, "-N", "-B",
         "-e", f"SHOW CREATE TABLE `{table}`"],
        capture_output=True, text=True)
    if r.returncode != 0:
        raise SystemExit(f"读取 {table} 失败: {r.stderr.strip()}")
    # -B 输出为 "表名\tDDL"
    ddl = r.stdout.split("\t", 1)[1].strip() if "\t" in r.stdout else ""
    if not ddl:
        raise SystemExit(f"{table} 返回空 DDL")
    # 还原被 -B 转义掉的换行/制表符
    return ddl.replace("\\n", "\n").replace("\\t", "\t")


def main() -> None:
    if len(sys.argv) != 4:
        raise SystemExit(__doc__)
    user, pwd, db = sys.argv[1:4]

    ddls = {}
    for t in TABLES:
        ddls[t] = show_create(user, pwd, db, t)

    lines = [
        "// Code generated from production schema (SHOW CREATE TABLE). DO NOT EDIT BY HAND.",
        "//",
        "// 这些 DDL 直接取自生产库的真实结构，不手写、不猜测。",
        "// 生产库结构变更后需重新生成，否则新装库会与生产库漂移。",
        "// 重新生成：python3 internal/install/gen_schema.py <user> <pass> <db>",
        "package install",
        "",
        "// tableDDL 建表语句（顺序固定，便于 diff 比对）",
        "var tableDDL = []struct {",
        "\tName string",
        "\tSQL  string",
        "}{",
    ]

    for t in TABLES:
        sql = ddls[t]
        # 去掉 AUTO_INCREMENT=NN：那是数据状态，不是结构
        sql = re.sub(r"\s+AUTO_INCREMENT=\d+", "", sql)
        # 幂等化
        sql = sql.replace(f"CREATE TABLE `{t}`",
                          f"CREATE TABLE IF NOT EXISTS `{t}`", 1)
        # 转义成 Go 解释型字符串。换行必须变成 \n 两字符（不能双重转义）
        esc = (sql.replace("\\", "\\\\")
                  .replace('"', '\\"')
                  .replace("\n", "\\n"))
        lines.append('\t{"%s", "%s"},' % (t, esc))

    lines.append("}")

    with open(OUT, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")

    # 自检：确认没有双重转义（\\n 会让 MySQL 收到字面反斜杠+n 而报 1064）
    gen = open(OUT, encoding="utf-8").read()
    if r"\\n" in gen:
        raise SystemExit("生成结果存在双重转义，请检查脚本")
    print(f"已生成 {OUT}（{len(TABLES)} 张表）")


if __name__ == "__main__":
    main()
