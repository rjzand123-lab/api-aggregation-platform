/* ============================================================
   plan-pricing.js 的纯函数测试（node 直接跑，无需浏览器）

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
const DB_BASIS = {
  available: true,
  model: 'deepseek-flash',
  peak: { input: 1.28, output: 5.12, cached: 0.0256 },
  offpeak: { input: 0.8, output: 3.2, cached: 0.016 },
  has_offpeak: true,
  peak_share: 5 * 7 / (7 * 24),   // billingPeakHours 实算 = 0.20833...
  cache_hit: 0.90,
  output_ratio: 0.0055,
  cache_divisor: 10,
};
ok(P.setBasis(DB_BASIS) === true, '合法基准必须被接受');
ok(P.ready() === true, '注入后 ready() 必须为 true');

const share = DB_BASIS.peak_share;
const blend = (p, o) => share * p + (1 - share) * o;
const inAvg = blend(1.28, 0.8);
const outAvg = blend(5.12, 3.2);
const cacheAvg = blend(0.0256, 0.016);

const avg = P.avgPrice();
eq(avg.input, inAvg, '峰谷加权输入价必须按真实占比（不是各取一半）', 1e-12);
eq(avg.output, outAvg, '峰谷加权输出价必须按真实占比', 1e-12);
eq(avg.cache, cacheAvg, '峰谷加权缓存价必须按真实占比', 1e-12);

// 各取一半的旧口径必须**不等于**现在的结果（否则改造没生效）
const halfIn = (1.28 + 0.8) / 2;
ok(Math.abs(avg.input - halfIn) > 1e-6, '加权价不得等于「各取一半」的旧口径');

// 计费比 = 未命中 10% + 输出 0.55% + 缓存 90%/10 = 0.1 + 0.0055 + 0.09 = 0.1955
eq(P.billingRatio(), 0.1 + 0.0055 + 0.09, '计费比必须是 0.1955', 1e-12);

// 每百万原始 token 成本
const wantRaw = 0.1 * inAvg + 0.9 * cacheAvg + 0.0055 * outAvg;
eq(P.costPerMillionRaw(), wantRaw, '每百万原始 token 成本公式', 1e-12);

// 按量单价 = 成本 / 计费比
eq(P.paygPerMillionBilling(), wantRaw / 0.1955, '按量付费单价 = 成本/计费比', 1e-12);

// 与后端 unitFromPriceRule 的一致性：后端算的是 0.6445（见审计报告）
eq(P.paygPerMillionBilling(), 0.6445, '按量单价必须约等于后端算出的 0.6445', 5e-4);

// ---- 4. 售价 ↔ token 双向换算必须自洽 ----

const mask = 1;
const discount = P.discountFor(mask);
eq(discount, 0.70, '初级档折扣 70%');
const payg = P.paygPerMillionBilling();
const tok = P.tokensForPrice(980, mask);
ok(tok > 0, 'tokensForPrice 必须给出正数');
// 向上取整到万位：结果应当是 10000 的整数倍
eq(tok % 10000, 0, 'tokensForPrice 结果必须是万位向上取整');
// 反算回去的售价不应高于原价（向上取整会让它略低或相等）
const back = P.priceForTokens(tok, mask);
ok(back <= 9.8 + 1e-9, '反算售价不得高于原价（向上取整方向对用户有利）');
ok(back > 9.8 * 0.9, '反算售价不应偏离原价超过 10%（取整粒度太大说明公式错）');

// 折扣档位关系：初级比中高档贵
ok(P.discountFor(1) > P.discountFor(2), '初级档折扣应小于中高档（单价更高）');
eq(P.discountFor(2), P.discountFor(4), '中/高/最高档折扣应相同');
eq(P.discountFor(4), P.discountFor(8), '中/高/最高档折扣应相同');

// ---- 5. analyze 的自洽性 ----

const a = P.analyze(980, tok);
ok(a.ready === true, '注入后 analyze().ready 必须为 true');
eq(a.paygPerMillion, payg, 'analyze 回传的按量单价必须与 paygPerMillionBilling 一致', 1e-12);
// 按目标折扣标定的 token，实际「便宜多少」应接近 1-折扣 = 30%
// （ratio = 包单价/按量单价 ≈ discount = 0.70，所以 1-ratio ≈ 0.30）
eq(1 - a.ratio, 0.30, '按目标折扣标定的 token，实际应比按量便宜 30%', 2e-3);

// ---- 6. 峰占比为 0（降级兜底）时按全谷价算，不得变 NaN ----

ok(P.setBasis(Object.assign({}, DB_BASIS, { peak_share: 0 })) === true, 'peak_share=0 应被接受（降级兜底）');
eq(P.avgPrice().input, 0.8, 'peak_share=0 时应全按谷价', 1e-12);
ok(P.paygPerMillionBilling() > 0, '降级时仍应算出正单价，不得 NaN');

// ---- 7. 峰占比越界必须被夹紧 ----

P.setBasis(Object.assign({}, DB_BASIS, { peak_share: 5 }));
eq(P.avgPrice().input, 1.28, 'peak_share>1 必须夹到 1（全峰价）', 1e-12);
P.setBasis(Object.assign({}, DB_BASIS, { peak_share: -3 }));
eq(P.avgPrice().input, 0.8, 'peak_share<0 必须夹到 0（全谷价）', 1e-12);

// ---- 8. 缓存命中率越界也必须被夹紧 ----

P.setBasis(Object.assign({}, DB_BASIS, { cache_hit: 1.5 }));
eq(P.billingRatio(), 0 + 0.0055 + 0.1, 'cache_hit>1 夹到 1 后计费比应为 0.1055', 1e-12);

// ---- 9. 无谷价时峰谷等价，不得变成 0 ----

P.setBasis({
  available: true,
  peak: { input: 0.8, output: 2.8, cached: 0.23 },
  offpeak: { input: 0.8, output: 2.8, cached: 0.23 },
  has_offpeak: false,
  peak_share: 0.2,
  cache_hit: 0.9,
  output_ratio: 0.0055,
  cache_divisor: 10,
});
eq(P.avgPrice().input, 0.8, '无谷价时加权价必须等于峰价', 1e-12);
ok(P.paygPerMillionBilling() > 0, '无谷价时单价必须为正');

// ---- 汇总 ----

if (failed > 0) {
  console.error('\n' + failed + ' 项失败，' + passed + ' 项通过');
  process.exit(1);
}
console.log('plan-pricing.test.js: 全部 ' + passed + ' 项通过');
