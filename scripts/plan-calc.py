#!/usr/bin/env python3
"""Token Plan 包额度计算器。

用法：
    python3 scripts/plan-calc.py                 # 打印四档 × 六价位的完整表
    python3 scripts/plan-calc.py --csv           # 输出商品导入 CSV
    python3 scripts/plan-calc.py --price 25      # 只算某个价位
    python3 scripts/plan-calc.py --version 50    # 只算 50% 峰价版
    python3 scripts/plan-calc.py --csv --version both   # 两版一起导出

## 为什么要有这个脚本

docs/token-plan/ 里 24 个包的额度全是按公式算出来的。手抄数字迟早出错，
而这里错一位，用户就少拿或多拿几十万 token。所以规则文件里写「改价就
整表重算」时，必须真的有个能重算的东西。

## 公式（与 internal/app 同源，改公式必须同时改代码）

2026-12-07 起额度就是 **token 总数**，不再拆三项、也不再打折：

    额度 token = 售价 ÷ (BASE × 包倍率) × 1e6      ← 这就是入库的 token_limit

    其中 BASE = 0.032026×92% + 1.601304×7% + 6.405216×1% = 0.20561
         （官方峰价八折加权；2026-12-10 修正峰价被打两次八折的问题）
         92/7/1 只用于算 BASE（成本估算），**不参与扣减**

## 两个版本（2026-12-08 新增 50% 峰价版）

    100% 峰价版  BASE = 0.20561   假设用户全在高峰时段跑
    50%  峰价版  BASE = 0.15416   假设用户峰谷各半
    50% 初级/中级（Lite）BASE = 0.17879  只多给 15%，压住免费池并发

同样的售价，50% 版给的额度更多，因为它假设的用量成色更便宜。
两版的差别只有 BASE，包倍率与公式完全相同。

## 为什么不再乘 COEF（历史值 0.163）

旧口径把额度标成「计费 token」（未命中 + 输出 + 缓存/10），于是同样 10 元
在卡上写 1952 万、实际能跑 1.198 亿。需求方定稿：额度是总数，缓存命中/
未命中/输出一视同仁累加，达到即用完——「那 93/6/1 是为了方便做包，
不是一定要那样」。所以卡片数字就是可用 token 数，用户能拿官方账单对账。

## 为什么改成单一合计池

三项独立扣减会在「命中额度先耗尽」时停掉整个包，而此时未命中/输出还剩
一半以上——重度缓存用户（命中率 96%+）最先撞上这个墙，看到「还有 52%
却不能用」。产品决策：不再拆三项，合计扣完才停。

## 为什么 token_limit 必须是原始 token

扣减走 app.PlanTokens（输入含缓存 + 输出），标定必须同源。用原始 token
标定后，卡片上的数字就是能用的数字，与官方 API 的账单口径也一致。
"""
import argparse

# 锚模型（deepseek-flash）高峰价，元/百万原始 tokens。
# 2026-12-10：修正为官方八折（此前峰价被打了两次八折，谷价只打一次）。
#   官方美元价 × 6.6721 汇率 × 0.8：
#   0.006×6.6721×0.8 = 0.03202608 / 0.30×6.6721×0.8 = 1.601304 / 1.20×6.6721×0.8 = 6.405216
PLAN_HIT = 0.03202608
PLAN_MISS = 1.601304
PLAN_OUT = 6.405216

# 谷价（与 price_rules 的 *_offpeak 列一致）
OFF_HIT = 0.0160
OFF_MISS = 0.80
OFF_OUT = 3.20

# 用户画像成色（三项互斥，和为 100%）
# 注意：MISS 必须独立给值，不能用 1-MIX_HIT 代替——那会把输出重复计入未命中。
MIX_HIT = 0.92
MIX_MISS = 0.07
MIX_OUT = 0.01

# 缓存按 1/N 计入额度。**现在恒为 1**（不打折），与 app.tokenPlanCacheDivisor 一致。
CACHE_DIV = 1

# 取整到 5 位，与 internal/app/planbaseunit.go 的 PlanBaseUnit 逐字一致。
# 不取整会得到 0.2056074336，与后端 0.20561 差 0.001%，导致脚本算出的额度
# 与库里实际入库值对不上，对账时白费一轮排查。
BASE_100 = round(PLAN_HIT * MIX_HIT + PLAN_MISS * MIX_MISS + PLAN_OUT * MIX_OUT, 5)

# 50% 峰价版：峰谷各取一半再按同一套成色加权。
# 与 BASE_100 的差别只有三档单价，成色与公式完全相同。
BASE_50 = round(
    (PLAN_HIT + OFF_HIT) / 2 * MIX_HIT
    + (PLAN_MISS + OFF_MISS) / 2 * MIX_MISS
    + (PLAN_OUT + OFF_OUT) / 2 * MIX_OUT,
    5,
)

# 原始 token → 额度 token 的系数，与 app.planBillPerRaw() 逐字一致。
COEF = MIX_MISS + MIX_OUT + MIX_HIT / CACHE_DIV

# 四档包倍率，与 internal/app/planmultiplier_tier.go 的 planTierMultiplier 一致。
#
# 2026-12-10 改为「档位相对官方价的固定比例」，不再围绕按量价调：
#
#   K = C / 1.8      （C 是历史四档系数 0.55/0.845/1.28/1.80）
#   R = 0.8 × K      （R = 该档套餐价 ÷ 按量付费价）
#
# 由于 PlanBaseUnit 本身就是官方八折价，而按量付费也是官方八折，
# 所以 R 同时等于「相对官方价的比例 × 0.8」：
#
#   档位   C       R         相对官方
#   初级   0.55    0.244444  24.44%
#   中级   0.845   0.375556  37.56%
#   高级   1.28    0.568889  56.89%
#   最高   1.80    0.800000  80.00%
#
# 四档全部比官方便宜，且全部比按量付费便宜 20%~76%（买包永远划算）。
TIERS = [
    ("初级包", 1, 0.24444444, "初级经济渠道"),   # 0.8 × 0.55/1.8
    ("中级包", 2, 0.37555556, "标准渠道"),       # 0.8 × 0.845/1.8
    ("高级包", 4, 0.56888889, "高级渠道"),       # 0.8 × 1.28/1.8
    ("最高包", 8, 0.80000000, "最高渠道"),       # 0.8 × 1.8/1.8
]
# 基准价位（初级档），其余档位 = 基准 × 跨档倍率
PRICES = [9.8, 10, 18.9, 38.9, 99, 300]
# 跨档倍率：第 N 档的价格 = 初级价 × 该倍率
TIER_FACTORS = {1: 1.0, 2: 1.3, 4: 1.6, 8: 2.0}

# 均衡版在初级/中级用「保守基准」，只多给 15%（需求方 2026-12-08）
#
# 理由：这两档的源全是免费号池，没有付费容量兜底。给 +23% 会把免费池
# 的并发吃满，所有初级用户体验一起变慢——卖出去的额度变成排队时间。
# 与 internal/app/planbaseunit.go 的 PlanBaseUnitBalancedLite 逐字一致。
BASE_50_LITE = round(BASE_100 / 1.15, 5)

# 版本 → (名称后缀, 备注前缀)
#
# 后缀进商品名（货架上两版并列，用户一眼看到同名不同量），
# 前缀进 remark（后台列表里也能区分，不靠名字）。
# 基准值按档位现取，见 base_of()。
VERSIONS = {
    "100": ("", "全峰版"),
    "50": ("·均衡版", "峰谷各半版"),
}


def base_of(version, tier_mask):
    """按版本与档位取标定基准（与 app.PlanBaseUnitByVersion 逐字一致）。"""
    if version != "50":
        return BASE_100
    if tier_mask in (1, 2):
        return BASE_50_LITE
    return BASE_50


def calc(price, mult, base):
    """返回 (原始token额度, 入库额度, 折合单价)。"""
    unit = base * mult
    raw = round(price / unit * 1_000_000)
    bill = round(raw * COEF)   # COEF=1，两者相等；保留算式以便将来再引入折算
    return raw, bill, price / bill * 1e6


def rows(prices, versions):
    """逐个商品产出一行。

    ## 售价按档位翻倍（2026-12-08）

    同一个「基准价位」p 在不同档位卖不同价：

        档位售价 = p × TIER_FACTORS[tier]

    而包倍率也同比例放大（见 TIERS），两者在公式里约掉，
    **额度与改造前逐字相同**。改价不改额度是本次的唯一要求
    （需求方：「你给这么多额度吗？那肯定人人都愿意来买最高的呀，
    可问题是我最高那边耗池顶不住」）。
    """
    for key in versions:
        suffix, label = VERSIONS[key]
        for name, tier, mult, desc in TIERS:
            base = base_of(key, tier)
            for p in prices:
                price = round(p * TIER_FACTORS[tier], 2)
                raw, bill, unit = calc(price, mult, base)
                yield key, label, suffix, name, tier, mult, desc, price, unit, raw, bill


def main():
    ap = argparse.ArgumentParser(description="Token Plan 包额度计算器")
    ap.add_argument("--csv", action="store_true", help="输出商品导入 CSV")
    ap.add_argument("--price", type=float, action="append", help="只算指定价位（可多次）")
    ap.add_argument("--version", choices=["100", "50", "both"], default="100",
                    help="100=全峰版（默认），50=峰谷各半版，both=两版一起")
    args = ap.parse_args()
    prices = args.price or PRICES
    versions = ["100", "50"] if args.version == "both" else [args.version]

    if args.csv:
        print("name,tier_mask,mult,price_yuan,price_fen,unit_yuan_per_m,"
              "total_tokens,expire_days,remark")
        for key, label, suffix, name, tier, mult, desc, p, unit, raw, bill in rows(prices, versions):
            remark = f"{label}·{desc}·包倍率{mult}·单一合计池·按原始 token 标定"
            print(f"{name}{suffix}·{p}元,{tier},{mult},{p},{round(p * 100)},{unit:.4f},"
                  f"{bill},0,{remark}")
        return

    for key in versions:
        suffix, label = VERSIONS[key]
        print(f"# 【{label}】初级/中级 BASE = {base_of(key, 1):.6f}，"
              f"高级/最高 BASE = {base_of(key, 4):.6f} 元/百万原始 tokens")
    print(f"# 折算系数 COEF = {COEF:.3f}（原始 token → 额度 token，现为 1）\n")

    for key in versions:
        suffix, label = VERSIONS[key]
        print(f"## {label}（初级/中级 BASE = {base_of(key, 1)}，"
              f"高级/最高 BASE = {base_of(key, 4)}）\n")
        print("| 档位 | 售价 | 额度token(入库) | 折合单价 | 校验 |")
        print("|---|---|---|---|---|")
        for k, lb, sf, name, tier, mult, desc, p, unit, raw, bill in rows(prices, [key]):
            ok = "OK" if bill > 0 else "FAIL"
            print(f"| {name} ×{mult} | {p} 元 | {bill:,} | {unit:.4f} | {ok} |")
        print()


if __name__ == "__main__":
    main()
