#!/usr/bin/env python3
"""Token Plan 包额度计算器。

用法：
    python3 scripts/plan-calc.py                 # 打印四档 × 六价位的完整表
    python3 scripts/plan-calc.py --csv           # 输出商品导入 CSV
    python3 scripts/plan-calc.py --price 25      # 只算某个价位

## 为什么要有这个脚本

docs/token-plan/ 里 24 个包的额度全是按公式算出来的。手抄数字迟早出错，
而这里错一位，用户就少拿或多拿几十万 token。所以规则文件里写「改价就
整表重算」时，必须真的有个能重算的东西。

## 公式（与 internal/app 同源，改公式必须同时改代码）

2026-12-07 起改为**单一合计池**，不再拆三项：

    原始 token 额度 = 售价 ÷ (BASE × 包倍率) × 1e6
    计费 token 额度 = 原始 token 额度 × COEF        ← 这才是入库的 token_limit

    其中 BASE = 0.0256×93% + 1.28×6% + 5.12×1% = 0.1518（官方峰价加权）
         COEF = 6% + 1% + 93%/10 = 0.163（每 1 原始 token 折多少计费 token）

## 为什么改成单一合计池

三项独立扣减会在「命中额度先耗尽」时停掉整个包，而此时未命中/输出还剩
一半以上——重度缓存用户（命中率 96%+）最先撞上这个墙，看到「还有 52%
却不能用」。产品决策：不再拆三项，合计扣完才停。

## 为什么 token_limit 用计费 token 而不是原始 token

扣减走 app.TokenPlanTokens（未命中 + 输出 + 缓存/10），标定必须同源，
否则「看到 6587 万、实际只能跑 1074 万」。用计费 token 标定后，
卡片上的数字就是能用的数字，与官方 API 的账单口径也一致。
"""
import argparse

# 锚模型（deepseek-flash）官方峰价，元/百万原始 tokens。
PLAN_HIT = 0.0256
PLAN_MISS = 1.28
PLAN_OUT = 5.12

# 用户画像成色（三项互斥，和为 100%）
# 注意：MISS 必须独立给值，不能用 1-MIX_HIT 代替——那会把输出重复计入未命中。
MIX_HIT = 0.93
MIX_MISS = 0.06
MIX_OUT = 0.01

# 缓存按 1/10 计入额度（与 app.tokenPlanCacheDivisor 一致）
CACHE_DIV = 10

# 取整到 4 位，与 internal/app/planmultiplier.go 的 PlanBaseUnit 逐字一致。
# 不取整会得到 0.151808，与后端 0.1518 差 0.005%，导致脚本算出的额度
# 与库里实际入库值对不上（每 1 亿 token 差 5000 个），对账时白费一轮排查。
BASE = round(PLAN_HIT * MIX_HIT + PLAN_MISS * MIX_MISS + PLAN_OUT * MIX_OUT, 4)

# 原始 token → 计费 token 的系数，与 app.planBillPerRaw() 逐字一致
COEF = MIX_MISS + MIX_OUT + MIX_HIT / CACHE_DIV

# 四档包倍率，与 internal/app/planmultiplier_tier.go 的 planTierMultiplier 一致。
# 全部 < 1（让利），前提是包走免费号池/低价付费源；走官方价会亏。
TIERS = [
    ("初级包", 1, 0.55, "初级经济渠道"),
    ("中级包", 2, 0.65, "标准渠道"),
    ("高级包", 4, 0.80, "高级渠道"),
    ("最高包", 8, 0.90, "最高渠道"),
]
PRICES = [9.8, 10, 18.9, 38.9, 99, 300]


def calc(price, mult):
    """返回 (原始token额度, 计费token额度, 折合单价)。"""
    unit = BASE * mult
    raw = round(price / unit * 1_000_000)
    bill = round(raw * COEF)
    return raw, bill, price / bill * 1e6


def rows(prices):
    for name, tier, mult, desc in TIERS:
        for p in prices:
            raw, bill, unit = calc(p, mult)
            yield name, tier, mult, desc, p, unit, raw, bill


def main():
    ap = argparse.ArgumentParser(description="Token Plan 包额度计算器")
    ap.add_argument("--csv", action="store_true", help="输出商品导入 CSV")
    ap.add_argument("--price", type=float, action="append", help="只算指定价位（可多次）")
    args = ap.parse_args()
    prices = args.price or PRICES

    if args.csv:
        print("name,tier_mask,mult,price_yuan,price_fen,unit_yuan_per_m,"
              "total_tokens,expire_days,remark")
        for name, tier, mult, desc, p, unit, raw, bill in rows(prices):
            remark = f"{desc}·包倍率{mult}·单一合计池·按计费token标定"
            print(f"{name}·{p}元,{tier},{mult},{p},{round(p * 100)},{unit:.4f},"
                  f"{bill},0,{remark}")
        return

    print(f"# 加权基础价 = {BASE:.6f} 元/百万原始 tokens")
    print(f"# 计费系数 COEF = {COEF:.3f}（原始 token → 计费 token）\n")
    print("| 档位 | 售价 | 原始token | 计费token(入库) | 折合单价 | 校验 |")
    print("|---|---|---|---|---|---|")
    for name, tier, mult, desc, p, unit, raw, bill in rows(prices):
        ok = "OK" if bill > 0 else "FAIL"
        print(f"| {name} ×{mult} | {p} 元 | {raw:,} | {bill:,} | {unit:.4f} | {ok} |")


if __name__ == "__main__":
    main()
