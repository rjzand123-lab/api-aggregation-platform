/* ============================================================
   自定义额度包 · 前后端公式一致性测试（node 直接跑，无需浏览器）

   运行：node static/js/user-shop-custom-quota.test.js

   ## 为什么必须有这组测试

   用户自己填金额或额度，页面会立刻显示「付 X 元得 Y token」。这个 Y
   必须与下单后真正入库的额度**完全相等**——差一点，用户拿页面上的数
   去核对就会发现「少给了」，而我们无法解释（他自己算的比我们准）。

   后端公式在 internal/app/plan_custom.go，前端在
   user-shop-custom-quota-calc.js。两边必须逐字同源，而「逐字同源」
   靠人眼比对是靠不住的，所以这里用后端算出的**真实数字**当夹具。

   ## 夹具从哪来

   下面的期望值全部由 Go 侧测试 TestCustomTokensMatchShelf 与
   TestCustomRoundTrip 覆盖过的同一套参数算出（10 元 × 四档、以及
   跨档组合）。任一侧改了公式而没改另一侧，这里立刻报红。
   ============================================================ */
'use strict';

globalThis.window = globalThis;
require('./plan-pricing-quota.js');
require('./plan-pricing.js');
require('./user-shop-custom-quota-calc.js');

const P = globalThis.PlanPricing;
const C = globalThis.ShopCustomQuotaCalc;

let failed = 0;
let passed = 0;

function eq(actual, expected, msg, tol) {
  const t = tol || 0;
  if (Math.abs(actual - expected) <= t) { passed++; return; }
  failed++;
  console.error('✗ ' + msg + '：期望 ' + expected + '，实际 ' + actual);
}

function ok(cond, msg) {
  if (cond) { passed++; return; }
  failed++;
  console.error('✗ ' + msg);
}

// 与后端当前口径一致的基准（0.20561 元/百万原始 token + 四档倍率）
//
// 2026-12-10：峰价修正为官方八折（1.60/6.40/0.032），基准 0.1644 → 0.20561，
// 四档倍率改为 R = 0.8 × C/1.8。此前峰价被打两次八折、谷价只打一次。
P.setBasis({
  available: true,
  peak: { input: 1.6, output: 6.4, cached: 0.032 },
  offpeak: { input: 0.80, output: 3.20, cached: 0.0160 },
  has_offpeak: true,
  peak_share: 0.2083,
  cache_hit: 0.92,
  output_ratio: 0.01,
  cache_divisor: 1,
  plan_base_unit: 0.20561,
  // 均衡版两档基准（2026-12-08 自定义也能选版本）：与 app.PlanBaseUnitByVersion 同值
  plan_base_unit_balanced: 0.15416,
  plan_base_unit_balanced_lite: 0.17879,
  // 谷价版基准（2026-12-11）：全峰版的一半（谷价 = 峰价 ÷ 2），四档统一
  // 0.20561/2 = 0.102805，后端取 5 位小数存 0.10280
  plan_base_unit_valley: 0.10280,
  // 2026-12-11：利润优先定稿 R = 0.400 / 0.410 / 0.466 / 0.477，
  // 四档均 < 1；与 app.planTierMultiplier 逐字一致。
  tier_multiplier: { 1: 0.400, 2: 0.410, 4: 0.466, 8: 0.477 },
});

// 用户档位 0（初级）、跨档倍率表（与 app.crossTierFactors 同值）
const EST = {
  user_tier: 0,
  cross_tier: [
    { span: 0, factor: 1.0 }, { span: 1, factor: 1.24 },
    { span: 2, factor: 1.24 }, { span: 3, factor: 1.24 },
  ],
  custom_min_fen: 100,
  custom_max_fen: 5000000,
};

const ctx = C.context(EST);
ok(!!ctx, '换算上下文应可用');

// ---- ① 与货架预设包逐条一致（后端 TestCustomTokensMatchShelf 同参数） ----
// 2026-12-08：四档现在卖不同价（9.8 / 12.74 / 15.68 / 19.60），
// 所以按「该档的实际标价」比对，而不是一律 10 元。
// 额度 = 售价 ÷ (基准 × 包倍率)，与后端逐字同式。
const SHELF = [
  [1, 980, 119157629],   // 初级包·9.80元
  [2, 1274, 151126748],  // 中级包·12.74元
  [4, 1568, 163649962],  // 高级包·15.68元
  [8, 1960, 199845079],  // 最高包·19.60元
];
SHELF.forEach(function (x) {
  const mask = x[0], fen = x[1], want = x[2];
  const c = C.context(Object.assign({}, EST, { user_tier: C.tierIndex(mask) }));
  eq(C.tokensOfPay(c, fen, mask), want,
     '档位 ' + mask + ' 付 ' + fen + ' 分应得 ' + want);
});

// ---- ② 买包与用户档位无关（2026-12-08 核心不变式） ----
// 需求方：不存在「密钥档位越高，买包越便宜」。同档同价，谁买都一样。
const base = C.tokensOfPay(ctx, 1000, 8);  // 初级用户
[0, 1, 2, 3].forEach(function (tier) {
  const c = C.context(Object.assign({}, EST, { user_tier: tier }));
  eq(C.tokensOfPay(c, 1000, 8), base,
     '用户档位 ' + tier + ' 买最高档应得同样额度（买包不按档加价）');
});
ok(base > 0, '最高档额度应为正数');

// ---- ③ 正反算闭合（与后端 TestCustomRoundTrip 同参数） ----
[1, 2, 4, 8].forEach(function (mask) {
  [0, 1, 2, 3].forEach(function (tier) {
    const c = C.context(Object.assign({}, EST, { user_tier: tier }));
    [1000, 5000, 10000, 30000].forEach(function (fen) {
      const tok = C.tokensOfPay(c, fen, mask);
      const back = C.payOfTokens(c, tok, mask);
      // 两次取整 + 补偿，允许 2 分误差
      eq(back, fen, '档位 ' + mask + ' 用户 ' + tier + '：' + fen + ' 分往返', 2);
    });
  });
});

// ---- ④ 按额度下单不少给（后端 TestCustomByTokensRoundsUp 同参数） ----
const TOK = 10000001;
const pay = C.payOfTokens(ctx, TOK, 1);
ok(pay > 0, '反算金额应为正');
ok(C.tokensOfPay(ctx, pay, 1) >= TOK, '付 ' + pay + ' 分必须至少拿到 ' + TOK + ' token');

// ---- ⑤ 非法入参不得算出「看起来合法」的数 ----
eq(C.tokensOfPay(ctx, 0, 1), 0, '金额 0 应返回 0');
eq(C.tokensOfPay(ctx, 1000, 3), 0, '组合掩码 3 应拒绝');
eq(C.tokensOfPay(ctx, 1000, 0), 0, '档位 0 应拒绝');
eq(C.payOfTokens(ctx, 0, 1), 0, '额度 0 应返回 0');
eq(C.tierIndex(3), -1, '组合掩码的档位序号应为 -1');

// ---- ⑥ 元字符串解析不经过浮点（9.9 元不能变成 989 分） ----
eq(C.yuanToFen('9.9'), 990, '9.9 元应为 990 分');
eq(C.yuanToFen('9.99'), 999, '9.99 元应为 999 分');
eq(C.yuanToFen('10'), 1000, '10 元应为 1000 分');
eq(C.yuanToFen('0.01'), 1, '0.01 元应为 1 分');
eq(C.yuanToFen('abc'), 0, '非数字应返回 0');
eq(C.yuanToFen('1.234'), 0, '三位小数应拒绝');

// ---- ⑦ 均衡版（2026-12-08 需求方选 A：自定义也能选版本） ----
// 期望值由后端 TestCustomBalancedMatchesPreset 算出，两边必须逐字相等。
// 同样 9.8 元：标准版与均衡版的差额就是「同价多给」的那个比例。
// 用「同级购买」上下文：后端那条测试是 payFen = 980 × 跨档倍率，
// 等价于同档用户付 9.8 元。这里直接换 userTier 而不是改金额，是为了
// 让期望值与后端逐字相同（金额相同、档位相同、只有版本不同）。
function sameTierCtx(tier) {
  return C.context(Object.assign({}, EST, { user_tier: tier }));
}
// 2026-12-08：四档卖不同价，期望值按各档实际标价（980/1274/1568/1960 分）。
eq(C.tokensOfPay(sameTierCtx(0), 980, 1, true), 137032272, '初级均衡版 9.80 元');
eq(C.tokensOfPay(sameTierCtx(1), 1274, 2, true), 173797029, '中级均衡版 12.74 元');
eq(C.tokensOfPay(sameTierCtx(2), 1568, 4, true), 218267181, '高级均衡版 15.68 元');
eq(C.tokensOfPay(sameTierCtx(3), 1960, 8, true), 266542208, '最高均衡版 19.60 元');

// 均衡版必须比标准版给得多，否则版本开关没有意义
[1, 2, 4, 8].forEach(m => {
  const std = C.tokensOfPay(ctx, 980, m, false);
  const bal = C.tokensOfPay(ctx, 980, m, true);
  ok(bal > std, '档位 ' + m + ' 均衡版应多于标准版');
});

// 不传 balanced 时必须与传 false 一致（老调用点不受影响）
eq(C.tokensOfPay(ctx, 980, 8), C.tokensOfPay(ctx, 980, 8, false), '省略版本应等同标准版');
eq(C.payOfTokens(ctx, 66234117, 8), C.payOfTokens(ctx, 66234117, 8, false), '省略版本应等同标准版');

// 按 token 反算：均衡版应付更少（同量更便宜）
const stdPay = C.payOfTokens(ctx, 66234117, 8, false);
const balPay = C.payOfTokens(ctx, 66234117, 8, true);
ok(balPay > 0 && balPay < stdPay,
  '同样 66,234,117 token，均衡版应更便宜（标准 ' + stdPay + ' 分，均衡 ' + balPay + ' 分）');
// 反算回来不能少给
ok(C.tokensOfPay(ctx, balPay, 8, true) >= 66234117, '均衡版反算后正算回来不能少给');

// ---- 谷价版（2026-12-11）：额度是标准版的 2 倍 ----
//
// 谷价基准 = 标准版一半，所以同样的钱给 2 倍额度。容差放宽到 1e-6 是
// 因为基准取 5 位小数（0.10280 vs 0.20561/2 = 0.102805），比值不是精确 2。
// 期望值按各档实际标价（980/1274/1568/1960 分）× 谷价基准 0.10280 ×
// 各档倍率推出，与后端 PlanBaseUnitByVersion("0") 逐字同源。
const VALLEY_TIER = {
  1: 238326848, // 初级谷价版 9.80 元
  2: 302268198, // 中级谷价版 12.74 元
  4: 327315843, // 高级谷价版 15.68 元
  8: 399709599, // 最高谷价版 19.60 元
};
const TIER_FEN = { 1: 980, 2: 1274, 4: 1568, 8: 1960 };
[1, 2, 4, 8].forEach(m => {
  const want = VALLEY_TIER[m];
  eq(C.tokensOfPay(sameTierCtx(C.tierIndex(m)), TIER_FEN[m], m, '0'), want,
     '档位 ' + m + ' 谷价版 ' + TIER_FEN[m] + ' 分');
  const std = C.tokensOfPay(ctx, TIER_FEN[m], m, '100');
  const val = C.tokensOfPay(ctx, TIER_FEN[m], m, '0');
  ok(val > std * 1.99 && val < std * 2.01,
    '档位 ' + m + ' 谷价版应约等于标准版 2 倍（标准 ' + std + '，谷价 ' + val + '）');
  // 谷价版必须比均衡版还多：三档单调递增，用户才看得懂「越便宜的版本额度越多」
  const bal = C.tokensOfPay(ctx, TIER_FEN[m], m, '50');
  ok(val > bal, '档位 ' + m + ' 谷价版应多于均衡版（谷价 ' + val + '，均衡 ' + bal + '）');
});
// 谷价版按 token 反算：同量更便宜
const vPay = C.payOfTokens(ctx, 66234117, 8, '0');
ok(vPay > 0 && vPay < stdPay, '同样 66,234,117 token，谷价版应最便宜（谷价 ' + vPay + ' 分）');
ok(C.tokensOfPay(ctx, vPay, 8, '0') >= 66234117, '谷价版反算后正算回来不能少给');

// 版本入参的向后兼容：旧调用点省略 version 或用 boolean，行为不变
eq(C.tokensOfPay(ctx, 980, 1, false), C.tokensOfPay(ctx, 980, 1),
   '旧布尔 false 入参必须等同全峰版');
eq(C.tokensOfPay(ctx, 980, 1, true), C.tokensOfPay(ctx, 980, 1, '50'),
   '旧布尔 true 入参必须等同均衡版');

// ---- 汇总 ----
if (failed > 0) {
  console.error('\n' + failed + ' 项失败，' + passed + ' 项通过');
  process.exit(1);
}
console.log('user-shop-custom-quota.test.js: 全部 ' + passed + ' 项通过');
