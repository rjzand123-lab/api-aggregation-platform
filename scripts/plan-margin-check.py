#!/usr/bin/env python3
"""额度包定价三约束验证器（2026-12-11 定稿）。

## 这个脚本回答什么

给定在售额度包与官方价格，逐包验证三条商业约束是否成立：

    约束1  套餐单价 < 我们按量付费单价 < 官方单价
    约束2  一半额度走官方时，成本 < 售价（初级档豁免，见下）
    约束3  全部额度走官方时，成本 < 售价（仅记录，不阻塞）

## 为什么必须写进脚本而不是靠人算

这三条约束**方向相反**：想让「一半走官方也赚」要把 R 调大（套餐贵、
给得少），想让「比按量便宜」要把 R 调小（套餐便宜、给得多）。
两者同时成立的区间是：

    官方成本 / (2 × 按量单价)  <  R  <  1

用 92/7/1 口径代入是 `0.625 < R < 1`——只有最高档能待在里面。
初级档 R=0.2444 远低于下界，所以初级**必然**不满足约束2。

这不是 bug，是定价结构决定的。所以初级档按「豁免」处理，前提是
**初级包不得路由到官方源**（初级全是免费上游）。任何试图「让初级也
满足约束2」的改动都会把它的额度砍掉 60% 以上，并压扁四档梯度。

## 两个口径别混（易错点）

    B100 = 0.20561     标定基准，来自官方 92/7/1 结构 × 0.8
    OFF92 = 0.257009   官方 92/7/1 加权单价
    PAYG92 = OFF92×0.8 = 0.205607   我们按量付费单价

注意 B100 与 PAYG92 在数值上相等（差 1.2e-5 的取整误差）。这不是巧合：
**套餐基准就是按量付费价**。所以「套餐单价 = 按量单价 × R」，R<1 即便宜，
约束1 天然成立。

成本侧用 **97/2.5/0.5** 口径（实测命中率），因为要算的是「用户真实跑起来
我们付多少钱」，不是「按标定结构假设付多少钱」。两个口径混用会得出
「套餐比按量贵 60%」这种自相矛盾的结论——2026-12-11 踩过这个坑。

## 用法

    python3 scripts/plan-margin-check.py              # 查真实库
    python3 scripts/plan-margin-check.py --json       # 机器可读
    python3 scripts/plan-margin-check.py --price 10   # 只验证 10 元档

退出码：全部满足（含豁免）→ 0；有未豁免项失败 → 1。
"""
import argparse
import json
import subprocess
import sys
from decimal import Decimal as D, ROUND_HALF_UP, getcontext

getcontext().prec = 30

# ---------------------------------------------------------------- 价格常量
# 官方美元峰价（USD / 百万 token）。谷价 = 峰价一半（DeepSeek 定价规则）。
FX = D('6.6721')                       # 后台汇率（与 price_rules 换算同源）
USD = {'hit': D('0.006'), 'miss': D('0.30'), 'out': D('1.20')}
OFF_PEAK = {k: v * FX for k, v in USD.items()}
OFF_OFF = {k: v / 2 for k, v in OFF_PEAK.items()}

# 标定结构（套餐额度按它算，92/7/1）
CAL = (D('0.92'), D('0.07'), D('0.01'))
# 实测结构（成本按它算，97/2.5/0.5）
REAL = (D('0.97'), D('0.025'), D('0.005'))

# 标定基准（元/百万 token）。与 internal/app/planbaseunit.go 逐字一致。
B100 = D('0.20561')      # 全峰版，四档共用
B_BAL_HI = D('0.15416')  # 均衡版 高级/最高
B_BAL_LO = D('0.17879')  # 均衡版 初级/中级

# 档位系数（与 internal/app/planmultiplier_tier.go 逐字一致）
R = {1: D('0.24444444'), 2: D('0.37555556'), 4: D('0.56888889'), 8: D('0.8')}
TIER = {1: '初级', 2: '中级', 4: '高级', 8: '最高'}

# 约束2 的豁免档位：初级。理由见文件头。
EXEMPT_HALF = {1}


def weighted(price, mix):
    h, m, o = mix
    return h * price['hit'] + m * price['miss'] + o * price['out']


OFF92 = weighted(OFF_PEAK, CAL)       # 官方单价（92/7/1）
PAYG92 = OFF92 * D('0.8')             # 我们按量付费单价
OFF97 = weighted(OFF_PEAK, CAL)       # 占位，下面按 REAL 重算
OFF97 = weighted(OFF_PEAK, REAL)
OFF97_OFF = weighted(OFF_OFF, REAL)   # 全谷价成本（均衡版用）


def cost_unit(kind, half_peak=True):
    """每百万 token 的官方成本。

    kind='100' 全峰包：按峰价（最坏情况，用户全在高峰跑）
    kind='bal' 均衡版：峰谷各半（峰时用量受 50% 上限约束）
    half_peak 保留给未来「一半峰一半谷」的其它组合，当前不参与判断。
    """
    return OFF97 if kind == '100' else (OFF97 + OFF97_OFF) / 2


def base_of(kind, mask):
    if kind == '100':
        return B100
    return B_BAL_LO if mask in (1, 2) else B_BAL_HI


def load_packs(price_filter=None):
    """从生产库读在售额度包。连不上返回空列表（调用方报错退出）。"""
    sql = ("SELECT id,name,price_fen,token_limit,tier_mask,"
           "CASE WHEN remark LIKE '%峰谷各半版%' THEN 'bal' ELSE '100' END "
           "FROM products WHERE kind='quota' AND enabled=1 AND price_fen>0")
    if price_filter:
        sql += " AND price_fen=%d" % int(price_filter * 100)
    sql += " ORDER BY tier_mask,6,price_fen"
    try:
        out = subprocess.run(
            ['mysql', '-h', 'localhost', '-u', 'api_yiqion_cn',
             '-pZ4bWfmxNaRSWewfe', 'api_yiqion_cn', '-N', '-e', sql],
            capture_output=True, text=True, timeout=20).stdout
    except Exception as e:                                  # noqa: BLE001
        print(f'读库失败：{e}', file=sys.stderr)
        return []
    rows = []
    for line in out.strip().split('\n'):
        if not line.strip():
            continue
        p = line.split('\t')
        rows.append(dict(id=int(p[0]), name=p[1], price_fen=int(p[2]),
                         q=int(p[3]), mask=int(p[4]), kind=p[5]))
    return rows


def check(pack):
    """验证单个包，返回结论字典。"""
    A = D(pack['price_fen']) / D('100')
    q = D(pack['q'])
    unit = A / (q / D('1e6'))            # 套餐单价
    cu = cost_unit(pack['kind'])

    # 约束1：套餐 < 按量 < 官方
    c1 = unit < PAYG92 < OFF92

    # 约束2：一半额度走官方，成本 < 售价
    z1 = (q / 2 / D('1e6')) * cu
    c2 = z1 < A

    # 约束3：全部走官方，成本 < 售价（仅记录）
    z2 = (q / D('1e6')) * cu
    c3 = z2 < A

    # 约束2 的豁免
    exempt = pack['mask'] in EXEMPT_HALF and pack['kind'] == '100'
    if pack['kind'] == 'bal' and pack['mask'] in EXEMPT_HALF:
        exempt = True

    return dict(
        id=pack['id'], name=pack['name'], tier=TIER.get(pack['mask'], '?'),
        kind='100%高峰' if pack['kind'] == '100' else '均衡版',
        A=str(A), q=int(q), unit=str(unit.quantize(D('0.0001'))),
        payg_unit=str(PAYG92.quantize(D('0.0001'))),
        off_unit=str(OFF92.quantize(D('0.0001'))),
        z1=str(z1.quantize(D('0.01'))), z2=str(z2.quantize(D('0.01'))),
        c1=c1, c2=c2, c3=c3, exempt=exempt,
        pass_all=c1 and (c2 or exempt),
    )


def main():
    ap = argparse.ArgumentParser(description='额度包定价三约束验证')
    ap.add_argument('--json', action='store_true', help='输出 JSON')
    ap.add_argument('--price', type=float, help='只验证该价位（元）')
    args = ap.parse_args()

    packs = load_packs(args.price)
    if not packs:
        print('没有读到在售额度包（检查数据库连接或 --price 过滤）',
              file=sys.stderr)
        return 2

    results = [check(p) for p in packs]

    if args.json:
        print(json.dumps(dict(
            prices=dict(off92=str(OFF92), payg=str(PAYG92), off97=str(OFF97)),
            packs=results), ensure_ascii=False, indent=2))
    else:
        print(f'官方单价 {OFF92:.6f} | 我们按量 {PAYG92:.6f} | '
              f'实测成本单价 {OFF97:.6f}（97/2.5/0.5）')
        print()
        hdr = ('{:<8}{:<5}{:<24}{:>8}{:>9}{:>10}{:>10}'
               '{:>10}{:>12}').format(
            '包类型', '档', '预设包', '售价', '套餐单价', 'z1(半官方)',
            'z2(全官方)', '约束1', '约束2')
        print(hdr)
        for r in results:
            c2 = '✅' if r['c2'] else ('豁免' if r['exempt'] else '❌')
            print(('{:<8}{:<5}{:<24}{:>8}{:>9}{:>10}{:>10}'
                   '{:>10}{:>12}').format(
                r['kind'], r['tier'], r['name'][:22], r['A'], r['unit'],
                r['z1'], r['z2'], '✅' if r['c1'] else '❌', c2))
        bad = [r for r in results if not r['pass_all']]
        print()
        if bad:
            print(f'❌ {len(bad)} 个包未通过（未豁免项）：')
            for r in bad:
                why = []
                if not r['c1']:
                    why.append('约束1 套餐不比按量便宜')
                if not r['c2'] and not r['exempt']:
                    why.append('约束2 一半官方仍亏')
                print(f"   - {r['name']}：{'；'.join(why)}")
        else:
            print(f'✅ 全部 {len(results)} 个包通过（初级档约束2 按豁免计）')
        print()
        print(f"约束3（全走官方）通过 {sum(1 for r in results if r['c3'])}"
              f'/{len(results)} 个——仅记录，不阻塞')

    return 0 if all(r['pass_all'] for r in results) else 1


if __name__ == '__main__':
    sys.exit(main())
