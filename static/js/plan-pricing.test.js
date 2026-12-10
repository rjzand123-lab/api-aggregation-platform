/* ============================================================
   plan-pricing.js 的纯函数测试（node 直接跑，无需浏览器）

   豁免：232 行（200 目标线之上，240 死线之下）。原因：这是
   plan-pricing.js 的单一测试文件，按「钉住的三件事」分节线性展开，
   每节共享同一份 DB_BASIS 夹具与同一组断言辅助（eq/ok）。拆开就要
   复制夹具与辅助函数，或另建共享模块——而测试的价值恰恰在于
   「独立验算、不调实现」，拆出共享层会把两份测试重新耦合。
   已确认：无重复函数（check-duplicates.sh 对本文件只有 blend 一条，
   那是测试为独立验算按同式重写、刻意不调实现，非真重复）；
   职责单一（只测 plan-pricing.js）；无法按子流程继续拆。

   运行：node static/js/plan-pricing.test.js

   ## 为什么必须有这组测试

   这个文件是后台建包与用户端说明卡的**唯一**换算实现。它算错一次，
   后台标定的 token_limit 与用户看到的数字会同时错，而对账时无从解释。

   ## 钉住的三件事

   ① 没有基准价时**不猜**（所有金额函数返回 0），不能退回旧硬编码价
   ② 有基准价时公式与后端 unitFromPriceRule 一致
   ③ 峰谷按真实占比加权，不是各取一半
   ============================================================ */
'use strict';

// 让 plan-pricing.js 在 node 里能挂到 globalThis（它写的是 window.*）
globalThis.window = globalThis;
// 顺序有依赖：plan-pricing.js 的 tokensForPrice 会转发到 PlanPricingQuota，
// 后者必须先挂上（或至少同时挂上），否则转发会落到「未加载」兜底返回 0。
require('./plan-pricing-quota.js');
require('./plan-pricing.js');

const P = globalThis.PlanPricing;

let failed = 0;
let passed = 0;

function eq(actual, expected, msg, tol) {
  const t = tol === undefined ? 1e-9 : tol;
  if (Math.abs(actual - expected) > t) {
    failed++;
    console.error('FAIL ' + msg + ': 实际 ' + actual + '，期望 ' + expected);
  } else {
    passed++;
  }
}

function ok(cond, msg) {
  if (!cond) {
    failed++;
    console.error('FAIL ' + msg);
  } else {
    passed++;
  }
}

// ---- 1. 未注入基准时必须「不猜」 ----

ok(P.ready() === false, '未注入基准时 ready() 应为 false');
eq(P.paygPerMillionBilling(), 0, '未注入基准时按量单价必须为 0（不得退回旧硬编码价）');
eq(P.costPerMillionRaw(), 0, '未注入基准时原始成本必须为 0');
eq(P.billingRatio(), 0, '未注入基准时计费比必须为 0');
eq(P.tokensForPrice(980, 1), 0, '未注入基准时 tokensForPrice 必须为 0，不得按旧价算出数');
eq(P.priceForTokens(16300000, 1), 0, '未注入基准时 priceForTokens 必须为 0');
ok(P.analyze(980, 16300000).ready === false, '未注入基准时 analyze().ready 必须为 false');
ok(P.avgPrice() === null, '未注入基准时 avgPrice() 必须为 null');

// ---- 2. 契约校验：脏数据必须被拒，不能让 NaN 传染 ----

ok(P.setBasis(null) === false, 'setBasis(null) 必须返回 false');
ok(P.setBasis({ available: false }) === false, 'available=false 必须返回 false');
ok(P.setBasis({ available: true }) === false, '缺少 peak/offpeak 必须返回 false');
ok(P.setBasis({
  available: true,
  peak: { input: 1.28, output: 5.12, cached: 0.0256 },
  offpeak: { input: 0.8, output: 3.2 },
}) === false, 'offpeak 缺 cached 必须返回 false（不能让 undefined 变 NaN）');
ok(P.setBasis({
  available: true,
  peak: { input: 0, output: 0, cached: 0 },
  offpeak: { input: 0, output: 0, cached: 0 },
}) === false, '峰价三档全 0 必须返回 false（price_rules 默认值 = 没配价）');

// ---- 3. 注入真实口径的基准，公式必须与后端一致 ----

// 生产 price_rules 里 deepseek-flash 的实际值（DB 实测）
//
// 2026-12-10：峰价修正为官方八折（1.60/6.40/0.032），谷价不变。
// 此前峰价被打了两次八折（1.28/5.12/0.0256），谷价只打一次，峰谷比错成 1.6。
const DB_BASIS = {
  available: true,
  model: 'deepseek-flash',
  peak: { input: 1.6, output: 6.4, cached: 0.032 },
  offpeak: { input: 0.8, output: 3.2, cached: 0.016 },
  has_offpeak: true,
  peak_share: 5 * 7 / (7 * 24),   // billingPeakHours 实算 = 0.20833...
  cache_hit: 0.92,
  output_ratio: 0.01,
  cache_divisor: 1,
  // 2026-12-07 新增：额度标定基准与包倍率（后端 ?route=plan_pricing 下发）
  // 2026-12-10：0.20561 = 0.92×0.032 + 0.07×1.60 + 0.01×6.40（92/7/1 成色，
  // 官方八折价）。此前 0.1644 是「峰价被打了两次八折」的产物。
  plan_base_unit: 0.20561,
  // 与 internal/app/planmultiplier_tier.go 的 planTierMultiplier 保持一致。
  // 2026-12-10 改为 R = 0.8 × C/1.8（C 是历史四档系数 0.55/0.845/1.28/1.80）。
  // 断言只钉单调性（倍率越高额度越少），所以数值本身不影响测试通过；
  // 但夹具用旧值会让后来的人以为前端还在用旧倍率。
  tier_multiplier: { 1: 0.24444444, 2: 0.37555556, 4: 0.56888889, 8: 0.8 },
};
ok(P.setBasis(DB_BASIS) === true, '合法基准必须被接受');
ok(P.ready() === true, '注入后 ready() 必须为 true');

const share = DB_BASIS.peak_share;
const blend = (p, o) => share * p + (1 - share) * o;
const inAvg = blend(1.6, 0.8);
const outAvg = blend(6.4, 3.2);
const cacheAvg = blend(0.032, 0.016);

const avg = P.avgPrice();
eq(avg.input, inAvg, '峰谷加权输入价必须按真实占比（不是各取一半）', 1e-12);
eq(avg.output, outAvg, '峰谷加权输出价必须按真实占比', 1e-12);
eq(avg.cache, cacheAvg, '峰谷加权缓存价必须按真实占比', 1e-12);

// 各取一半的旧口径必须**不等于**现在的结果（否则改造没生效）
const halfIn = (1.28 + 0.8) / 2;
ok(Math.abs(avg.input - halfIn) > 1e-6, '加权价不得等于「各取一半」的旧口径');

// 额度比 = 未命中 7% + 输出 1% + 缓存 92%（不打折）= 1.0
// 2026-12-07 定稿：额度是 token 总数，缓存命中不再按 1/10 折算，
// 所以每 1 个原始 token 折 1 个额度 token，比值恒为 1。
// 注意未命中仍是独立的 7%（= 1 - 0.92 - 0.01），不是 (1-0.92)=8%：
// 后者会把输出重复计入未命中，比值变成 1.01，成本虚高 1%。
eq(P.billingRatio(), 0.07 + 0.01 + 0.92, '额度比必须是 1.0（缓存不打折）', 1e-12);

// 每百万原始 token 成本（三项互斥：未命中 7% + 命中 92% + 输出 1%）
const wantRaw = 0.07 * inAvg + 0.92 * cacheAvg + 0.01 * outAvg;
eq(P.costPerMillionRaw(), wantRaw, '每百万原始 token 成本公式', 1e-12);

// 按量单价 = 成本 / 额度比（比值为 1 时两者相等）
eq(P.paygPerMillionBilling(), wantRaw, '按量付费单价 = 成本/额度比', 1e-12);

// ---- 4. 售价 ↔ token 双向换算必须自洽 ----

const mask = 1;
const payg = P.paygPerMillionBilling();
const tok = P.tokensForPrice(980, mask);
ok(tok > 0, 'tokensForPrice 必须给出正数');
// 向上取整到万位：结果应当是 10000 的整数倍
eq(tok % 10000, 0, 'tokensForPrice 结果必须是万位向上取整');
// 反算回去的售价不应高于原价（向上取整会让它略低或相等）
const back = P.priceForTokens(tok, mask);
ok(back <= 9.8 + 1e-9, '反算售价不得高于原价（向上取整方向对用户有利）');
ok(back > 9.8 * 0.9, '反算售价不应偏离原价超过 10%（取整粒度太大说明公式错）');

// ## 包倍率：额度必须随倍率递减（2026-12-06 取代「固定折扣」断言）
//
// 旧断言查 discountFor（0.70/0.60）——那是「包 = 按量价 × 固定折扣」
// 时代的产物，模型已废弃（见 plan-pricing-quota.js 文件头）。
// 新断言直接查倍率与额度：倍率越高，同样的钱给得越少。
const t1 = P.tokensForPrice(1000, 1);
const t2 = P.tokensForPrice(1000, 2);
const t4 = P.tokensForPrice(1000, 4);
const t8 = P.tokensForPrice(1000, 8);
ok(t1 > t2, '初级倍率 0.8 < 中级 1.0，同样售价应给更多额度');
ok(t2 > t4, '中级倍率 1.0 < 高级 1.6，应给更多额度');
ok(t4 > t8, '高级倍率 1.6 < 最高 2.0，应给更多额度');
// 与后端公式对齐：10 元中级包 = 10 / (plan_base_unit × 中级倍率) × 1e6
//
// 从夹具推导而不是写死数字：写死的话每次调倍率或基准价都要改测试，
// 而「改测试让它通过」正是最该避免的动作（这个断言已经因此漂移过两次）。
const baseUnit = P.planBaseUnit();
const midMult = P.tierMultiplier(2);
const wantTok = 10 / (baseUnit * midMult) * 1e6;
ok(Math.abs(t2 - wantTok) / wantTok < 0.01,
  '10 元中级包额度应约 ' + Math.round(wantTok).toLocaleString());

// ---- 5. analyze 的自洽性 ----

const a = P.analyze(980, tok);
ok(a.ready === true, '注入后 analyze().ready 必须为 true');
eq(a.paygPerMillion, payg, 'analyze 回传的按量单价必须与 paygPerMillionBilling 一致', 1e-12);
// ## 2026-12-06 断言变更：不再有「固定折扣」这回事
//
// 旧断言：1-ratio ≈ 0.30，因为 token 是按「按量价 × 0.70 折扣」标定的，
// 标定法与定价法同源，折扣必然是 0.70。
//
// 新断言：token 按「成本基准 0.1518 × 包倍率」标定，而 ratio 的分母是
// 按量售价（峰谷加权后约 0.65 元/百万计费 token）。两者不同源，所以
// 「便宜多少」是计算结果而非设定值，且**因档位而异**（初级让利、
// 高级加价）。这里只钉住「公式自洽」：ratio = 包单价 ÷ 按量单价。
const wantRatio = a.perMillion / payg;
eq(a.ratio, wantRatio, 'analyze 的 ratio 必须等于包单价 ÷ 按量单价', 1e-12);
ok(a.ratio > 0, 'ratio 必须为正数（基准可用时不应为 0）');

// ---- 6. 峰占比为 0（降级兜底）时按全谷价算，不得变 NaN ----

ok(P.setBasis(Object.assign({}, DB_BASIS, { peak_share: 0 })) === true, 'peak_share=0 应被接受（降级兜底）');
eq(P.avgPrice().input, 0.8, 'peak_share=0 时应全按谷价', 1e-12);
ok(P.paygPerMillionBilling() > 0, '降级时仍应算出正单价，不得 NaN');

// ---- 7. 峰占比越界必须被夹紧 ----

P.setBasis(Object.assign({}, DB_BASIS, { peak_share: 5 }));
eq(P.avgPrice().input, 1.6, 'peak_share>1 必须夹到 1（全峰价）', 1e-12);
P.setBasis(Object.assign({}, DB_BASIS, { peak_share: -3 }));
eq(P.avgPrice().input, 0.8, 'peak_share<0 必须夹到 0（全谷价）', 1e-12);

// ---- 8. 缓存命中率越界也必须被夹紧 ----

P.setBasis(Object.assign({}, DB_BASIS, { cache_hit: 1.5 }));
// 夹到 1 后：未命中 = 1 - 1 - 0.01 = -0.01 → 夹到 0；额度比 = 0 + 0.01 + 1 = 1.01
// （缓存不打折，所以命中那份按全量计入，比值恰好是 1 + 输出占比）
eq(P.billingRatio(), 0 + 0.01 + 1, 'cache_hit>1 夹到 1 后额度比应为 1.01', 1e-12);

// ---- 9. 无谷价时峰谷等价，不得变成 0 ----

P.setBasis({
  available: true,
  peak: { input: 0.8, output: 2.8, cached: 0.23 },
  offpeak: { input: 0.8, output: 2.8, cached: 0.23 },
  has_offpeak: false,
  peak_share: 0.2,
  cache_hit: 0.9,
  output_ratio: 0.0055,
  cache_divisor: 1,
});
eq(P.avgPrice().input, 0.8, '无谷价时加权价必须等于峰价', 1e-12);
ok(P.paygPerMillionBilling() > 0, '无谷价时单价必须为正');

// ---- 汇总 ----

if (failed > 0) {
  console.error('\n' + failed + ' 项失败，' + passed + ' 项通过');
  process.exit(1);
}
console.log('plan-pricing.test.js: 全部 ' + passed + ' 项通过');
