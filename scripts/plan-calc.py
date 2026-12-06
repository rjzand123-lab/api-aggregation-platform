#!/usr/bin/env python3
"""Token Plan 包额度计算器。

用法：
    python3 scripts/plan-calc.py                 # 打印四档 × 六价位的完整表
    python3 scripts/plan-calc.py --csv           # 输出商品导入 CSV
    python3 scripts/plan-calc.py --price 25      # 只算某个价位

## 为什么要有这个脚本

docs/token-plan/四档包模板.md 里 24 个包的额度全是按公式算出来的。
手抄数字迟早出错，而这里错一位，用户就少拿或多拿几十万 token。
所以规则文件里写「改价就整表重算」时，必须真的有个能重算的东西。

## 公式（与文档同源，改公式必须同时改文档）

    分项单价 = 0.398 × 包倍率              元/百万 tokens
    总额度   = 售价 ÷ 分项单价 × 1e6        四舍五入
    命中额度 = round(总额度 × 0.90)
    未命额度 = round(总额度 × 0.085)
    输出额度 = 总额度 - 命中 - 未命          吸收舍入差

0.398 = 0.05×0.90 + 2.60×0.085 + 8.80×0.015
      （Token Plan 分项售价 × 包内基准成色）
"""
import argparse

# 锚模型（deepseek-flash）官方峰价，元/百万 tokens。
# 2026-12-06 口径重定：旧值 0.05/2.60/8.80 是虚拟售价，与真实成本无关，
# 导致包额度只有官方谷价的 26%（客诉级偏差）。现改为官方价当分母。
PLAN_HIT = 0.0256
PLAN_MISS = 1.28
PLAN_OUT = 5.12

# 用户画像成色（三项互斥，和为 100%）
# 注意：MISS 必须独立给值，不能用 1-MIX_HIT 代替——那会把输出重复计入未命中。
MIX_HIT = 0.93
MIX_MISS = 0.06
MIX_OUT = 0.01

# 取整到 4 位，与 internal/app/planmultiplier.go 的 PlanBaseUnit 保持逐字一致。
# 不取整会得到 0.151808，与后端 0.1518 差 0.005%，导致脚本算出的额度
# 与库里实际入库值对不上（每 1 亿 token 差 5000 个），对账时白费一轮排查。
BASE = round(PLAN_HIT * MIX_HIT + PLAN_MISS * MIX_MISS + PLAN_OUT * MIX_OUT, 4)

TIERS = [
    ("初级包", 1, 0.8, "初级经济渠道"),
    ("中级包", 2, 1.0, "标准渠道"),
    ("高级包", 4, 1.6, "高级渠道"),
    ("最高包", 8, 2.0, "最高渠道"),
]
PRICES = [9.8, 10, 18.9, 38.9, 99, 300]


def calc(price, mult):
    """返回 (总额度, 命中, 未命中, 输出, 分项单价)。"""
    unit = BASE * mult
    total = round(price / unit * 1_000_000)
    hit = round(total * MIX_HIT)
    miss = round(total * MIX_MISS)
    out = total - hit - miss  # 吸收舍入差，保证三项和恒等于总额度
    return total, hit, miss, out, unit


def rows(prices):
    for name, tier, mult, desc in TIERS:
        for p in prices:
            total, hit, miss, out, unit = calc(p, mult)
            yield name, tier, mult, desc, p, unit, total, hit, miss, out


def main():
    ap = argparse.ArgumentParser(description="Token Plan 包额度计算器")
    ap.add_argument("--csv", action="store_true", help="输出商品导入 CSV")
    ap.add_argument("--price", type=float, action="append", help="只算指定价位（可多次）")
    args = ap.parse_args()
    prices = args.price or PRICES

    if args.csv:
        print("name,tier_mask,mult,price_yuan,price_fen,unit_yuan_per_m,"
              "total_tokens,tokens_hit,tokens_miss,tokens_out,expire_days,remark")
        for name, tier, mult, desc, p, unit, total, hit, miss, out in rows(prices):
            remark = (f"{desc}·包倍率{mult}"
                      f"·命中{MIX_HIT:.0%}/未命中{MIX_MISS:.0%}/输出{MIX_OUT:.0%}")
            print(f"{name}·{p}元,{tier},{mult},{p},{round(p * 100)},{unit:.4f},"
                  f"{total},{hit},{miss},{out},0,{remark}")
        return

    print(f"# 加权基础价 = {BASE:.6f} 元/百万 tokens\n")
    print("| 档位 | 售价 | 分项单价 | 总额度 | 命中输入93% | 未命中输入6% | 输出1% | 校验 |")
    print("|---|---|---|---|---|---|---|---|")
    for name, tier, mult, desc, p, unit, total, hit, miss, out in rows(prices):
        ok = "OK" if hit + miss + out == total else "FAIL"
        print(f"| {name} ×{mult} | {p} 元 | {unit:.4f} | {total:,} | "
              f"{hit:,} | {miss:,} | {out:,} | {ok} |")


if __name__ == "__main__":
    main()
