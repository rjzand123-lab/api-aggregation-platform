#!/usr/bin/env python3
"""额度包定价三约束验证器（2026-12-11 定稿，同日修正口径）。

## 三条约束

    约束1  同等金额：套餐 token > 我们按量付费 token > 官方 token
    约束2  一半额度走官方时，成本 < 售价
    约束3  全部走官方时成本 < 售价（仅记录，不阻塞）

## 口径纪律（2026-12-11 踩过的坑，务必遵守）

**三者比价必须用同一个命中结构。** 套餐、按量、官方是同一笔钱的三个
去处，只有在相同结构下比较才有意义。曾经用 97% 算按量、92% 算套餐，
得出「高级/最高比按量贵 60%」的假结论，差点把整个定价体系推倒。

- 标定结构 CAL = 92/7/1：决定套餐给多少 token（历史定价基准）
- 比价结构 = 用户在对比按钮里选的结构；本脚本默认 97/2.5/0.5
- 成本承诺线 = 97% 命中 / 0.6% 输出（用户可选的最坏输出率）

## 约束2 的 R 下界怎么来的

设套餐单价 P、官方单价 O：

    一半走官方成本 = (Q/2)×O/1e6，而 Q = 售价×1e6/P
    要 < 售价  ⇔  O/(2P) < 1  ⇔  P > O/2

又 P = B×R，B 是按量单价（=官方价×0.8），所以 R > O/(2B)。

97% 命中 / 0.6% 输出时 R 下界约 0.33。四档 R =
0.400 / 0.410 / 0.466 / 0.477，全部在界内，并在 97/2.5/0.5 下
只比按量多约 25/22/8/5%（全峰）与 8/6/8/5%（均衡），利润优先。

用法：
    python3 scripts/plan-margin-check.py
    python3 scripts/plan-margin-check.py --price 10
    python3 scripts/plan-margin-check.py --json

退出码 0 = 全部通过；1 = 有未豁免项失败。
"""
import argparse
import json
import subprocess
import sys
from decimal import Decimal as D, ROUND_HALF_UP, getcontext

getcontext().prec = 30

FX = D('6.6721')
USD = {'hit': D('0.006'), 'miss': D('0.30'), 'out': D('1.20')}
OFF_PEAK = {k: v * FX for k, v in USD.items()}
OFF_OFF = {k: v / 2 for k, v in OFF_PEAK.items()}

# 标定结构（套餐额度按它算，92/7/1）
CAL = (D('0.92'), D('0.07'), D('0.01'))
# 默认比价/成本结构（97/2.5/0.5）
CMP = (D('0.97'), D('0.025'), D('0.005'))
# 承诺线最坏结构：97% 命中 + 输出取允许上限 0.6%，其余算未命中
PROMISE = (D('0.97'), D('0.024'), D('0.006'))

B100 = D('0.20561')
B_BAL_HI = D('0.15416')
B_BAL_LO = D('0.17879')
R = {1: D('0.400'), 2: D('0.410'), 4: D('0.466'), 8: D('0.477')}
TIER = {1: '初级', 2: '中级', 4: '高级', 8: '最高'}
# 商品 mask → 实际源档位（api_sources.tier）。跨档倍数按后者计算。
TIER_INDEX = {1: 0, 2: 1, 4: 2, 8: 3}


def load_cross_factors():
    """从唯一计费来源读取跨档倍率，避免脚本另写一份后悄悄漂移。"""
    import re
    text = open('internal/app/crosstier.go', encoding='utf-8').read()
    m = re.search(r'var crossTierFactors = \[\]float64\{([^}]*)\}', text)
    if not m:
        raise RuntimeError('无法从 crosstier.go 读取 crossTierFactors')
    return [D(x.strip()) for x in m.group(1).split(',') if x.strip()]


CROSS = load_cross_factors()


def weighted(price, mix):
    h, m, o = mix
    return h * price['hit'] + m * price['miss'] + o * price['out']


O_CAL = weighted(OFF_PEAK, CAL)
PAYG_CAL = O_CAL * D('0.8')          # 按量单价（标定口径，≈B100）
O_CMP = weighted(OFF_PEAK, CMP)      # 官方单价（比价口径）
PAYG_CMP = O_CMP * D('0.8')         # 按量单价（比价口径）
O_PROMISE = weighted(OFF_PEAK, PROMISE)


def cost_unit(kind):
    """每百万 token 官方成本（按各版本的时段假设）。

    全峰版 → 全峰价（它本来就在峰时用）
    均衡版 → 峰谷各半（峰时上限 q/2，其余只能在谷时）
    谷价版 → 全谷价（峰时完全不能扣额度，用量必然全在谷时）
    """
    if kind == 'val':
        return weighted(OFF_OFF, PROMISE)
    if kind == '100':
        return O_PROMISE
    return (O_PROMISE + weighted(OFF_OFF, PROMISE)) / 2


def load_packs(price_filter=None):
    # 版本判定必须三态且谷价版优先（与 app.PlanVersionOfRemark 同序）：
    # 若只判均衡/全峰，谷价商品会被当成全峰版，成本按峰价高估一倍，
    # 于是「谷价版比按量省」的结论变成假的。
    sql = ("SELECT id,name,price_fen,token_limit,tier_mask,"
           "CASE WHEN remark LIKE '%谷价版%' THEN 'val' "
           "WHEN remark LIKE '%峰谷各半版%' THEN 'bal' ELSE '100' END "
           "FROM products WHERE kind='quota' AND enabled=1 AND price_fen>0")
    if price_filter:
        sql += " AND price_fen=%d" % int(round(price_filter * 100))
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


def check_pack(pack):
    A = D(pack['price_fen']) / D('100')
    q = D(pack['q'])
    unit = A / (q / D('1e6'))
    cu_all = cost_unit(pack['kind'])

    # 约束1：三者同结构、同时间口径比较。
    # 套餐单价不能直接用 A/(q/1e6) 与 PAYG_CMP 比——q 是按 CAL 标定的，
    # 换成 CMP 结构后同一批 token 的「官方价值」变了，但我们的售价没变。
    # 正确的比较是：同一笔钱 A，各自能买多少 token。
    #
    # 均衡版的「同口径」是峰谷各半：套餐按这个基准给额度，按量与官方
    # 也必须用 (峰价 + 谷价) / 2。此前这里漏了切换，把均衡版按量量
    # 按全峰计算，导致 q_payg 被低估、套餐优势被虚增。
    # 谷价版：两侧都取全谷价（买包按谷价标定，不买包同用法也走谷价计费），
    # 这样「省多少」才是真的；拿峰谷各半比会把按量侧抬高、优势虚增。
    if pack['kind'] == 'val':
        payg_cmp = weighted(OFF_OFF, CMP) * D('0.8')
        official_cmp = weighted(OFF_OFF, CMP)
    elif pack['kind'] == '100':
        payg_cmp, official_cmp = PAYG_CMP, O_CMP
    else:
        payg_cmp = (PAYG_CMP + O_CMP * D('0.8') / 2) / 2
        official_cmp = (O_CMP + weighted(OFF_OFF, CMP)) / 2
    q_pack = q
    q_payg = A * D('1e6') / payg_cmp
    q_official = A * D('1e6') / official_cmp
    c1 = q_pack > q_payg > q_official
    # 最低等级买家跨到该商品档位时，取该档可能遇到的最大跨档倍数。
    # 现在 1/2/3 档均为 1.24；不能只验证同档标准价而漏掉真实跨档账单。
    ti = TIER_INDEX.get(pack['mask'], 0)
    cross = max(CROSS[1:ti + 1]) if ti > 0 else D('1')
    q_payg_cross = q_payg / cross
    c1_cross = q_pack > q_payg_cross > q_official

    # 约束2：一半 q 走官方（承诺线成本）。按最保守情形：这一半全部
    # 发生在高峰。均衡版的峰时上限正好是 q/2，因此这种情形物理上可达，
    # 不能用峰谷各半价把它低估。
    #
    # 谷价版不适用「这一半全在峰时」这个最保守情形：它在峰时一分额度都
    # 不能扣（usergrant.PeakNone），所以「一半走官方」那一半也只能在谷时，
    # 按谷价成本算才是可达的上界。
    z1 = (q / 2 / D('1e6')) * (weighted(OFF_OFF, PROMISE)
                               if pack['kind'] == 'val' else O_PROMISE)
    c2 = z1 < A

    # 约束3：全部 q 走官方。全峰版全部按峰价；均衡版最多 q/2 在峰时，
    # 其余 q/2 只能按谷时，因此用峰谷各半成本。
    z2 = (q / D('1e6')) * cu_all
    c3 = z2 < A

    return dict(
        id=pack['id'], name=pack['name'], tier=TIER.get(pack['mask'], '?'),
        kind={'val': '谷价版', 'bal': '均衡版'}.get(pack['kind'], '100%高峰'),
        A=str(A), q=int(q),
        q_payg=int(q_payg.to_integral_value(rounding=ROUND_HALF_UP)),
        q_payg_cross=int(q_payg_cross.to_integral_value(rounding=ROUND_HALF_UP)),
        cross=str(cross),
        q_official=int(q_official.to_integral_value(rounding=ROUND_HALF_UP)),
        z1=str(z1.quantize(D('0.01'))), z2=str(z2.quantize(D('0.01'))),
        c1=c1, c1_cross=c1_cross, c2=c2, c3=c3,
        pass_all=c1 and c1_cross and c2,
    )


def main():
    ap = argparse.ArgumentParser(description='额度包定价三约束验证')
    ap.add_argument('--json', action='store_true')
    ap.add_argument('--price', type=float, help='只验证该价位（元）')
    args = ap.parse_args()

    packs = load_packs(args.price)
    if not packs:
        print('没有读到在售额度包', file=sys.stderr)
        return 2
    results = [check_pack(p) for p in packs]

    if args.json:
        print(json.dumps(dict(
            cal=dict(official=str(O_CAL), payg=str(PAYG_CAL)),
            cmp=dict(official=str(O_CMP), payg=str(PAYG_CMP)),
            promise=str(O_PROMISE), packs=results),
            ensure_ascii=False, indent=2))
    else:
        print(f'标定 92/7/1：官方 {O_CAL:.6f} / 按量 {PAYG_CAL:.6f}')
        print(f'比价 97/2.5/0.5：官方 {O_CMP:.6f} / 按量 {PAYG_CMP:.6f}')
        print(f'成本承诺线 97/2.4/0.6：{O_PROMISE:.6f}')
        print()
        print('{:<8}{:<5}{:<22}{:>7}{:>12}{:>12}{:>9}{:>9}{:>7}{:>7}'.format(
            '包类型', '档', '预设包', '售价', '套餐量', '按量量', 'z1半官方',
            'z2全官方', '约束1', '约束2'))
        for r in results:
            print('{:<8}{:<5}{:<22}{:>7}{:>12,}{:>12,}{:>9}{:>9}{:>7}{:>7}'.format(
                r['kind'], r['tier'], r['name'][:20], r['A'], r['q'],
                r['q_payg'], r['z1'], r['z2'],
                '✅' if r['c1'] else '❌', '✅' if r['c2'] else '❌'))
        bad = [r for r in results if not r['pass_all']]
        print()
        if bad:
            print(f'❌ {len(bad)} 个包未通过：')
            for r in bad:
                why = []
                if not r['c1']:
                    why.append(f"套餐量 {r['q']:,} ≤ 同档按量 {r['q_payg']:,}")
                if not r['c1_cross']:
                    why.append(f"跨档×{r['cross']} 时关系不成立，按量 {r['q_payg_cross']:,}")
                if not r['c2']:
                    why.append(f"一半官方成本 {r['z1']} ≥ 售价 {r['A']}")
                print(f"   - {r['name']}：{'；'.join(why)}")
        else:
            print(f'✅ 全部 {len(results)} 个包通过约束1（含最低等级跨档）+约束2')
        print(f"约束3（全官方）通过 {sum(1 for r in results if r['c3'])}"
              f'/{len(results)}（仅记录）')

    return 0 if all(r['pass_all'] for r in results) else 1


if __name__ == '__main__':
    sys.exit(main())
