/* ============================================================
   plan-pricing-quota.js 的标定基准测试（node 直接跑，无需浏览器）

   运行：node static/js/plan-pricing-quota.test.js

   ## 为什么单独一个文件

   plan-pricing.test.js 加完谷价版断言后 282 行超死线。基准三态选择
   （planBaseUnitFor）是 plan-pricing-quota.js 的职责，把谷价版专测
   放到按模块对齐的测试文件里，两边都不爆行数。

   依赖：plan-pricing-quota.js（被 plan-pricing.js 的 setBasis 绑定）、
   plan-pricing.js（setBasis 是唯一注入路径）。
   ============================================================ */
'use strict';

globalThis.window = globalThis;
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

// 与 plan-pricing.test.js 第 3 节同一份夹具（生产 price_rules 实测值）
const DB_BASIS = {
  available: true,
  model: 'deepseek-flash',
  peak: { input: 1.6, output: 6.4, cached: 0.032 },
  offpeak: { input: 0.8, output: 3.2, cached: 0.016 },
  has_offpeak: true,
  peak_share: 5 * 7 / (7 * 24),
  cache_hit: 0.92,
  output_ratio: 0.01,
  cache_divisor: 1,
  plan_base_unit: 0.20561,
  plan_base_unit_balanced: 0.15416,
  plan_base_unit_balanced_lite: 0.17879,
  plan_base_unit_valley: 0.10280,
  tier_multiplier: { 1: 0.400, 2: 0.410, 4: 0.466, 8: 0.477 },
};

ok(P.setBasis(DB_BASIS) === true, '含谷价基准的合法 basis 必须被接受');

// ---- ① 三态基准互不污染 ----

eq(P.planBaseUnitFor(1, '100'), 0.20561, '全峰版 → 全峰基准', 1e-12);
eq(P.planBaseUnitFor(1, '50'), 0.17879, '均衡版·初级 → lite 基准', 1e-12);
eq(P.planBaseUnitFor(4, '50'), 0.15416, '均衡版·高级 → 标准均衡基准', 1e-12);
eq(P.planBaseUnitFor(2, '50'), 0.17879, '均衡版·中级 → lite 基准', 1e-12);
eq(P.planBaseUnitFor(8, '50'), 0.15416, '均衡版·最高 → 标准均衡基准', 1e-12);
eq(P.planBaseUnitFor(1, '0'), 0.10280, '谷价版·初级 → 谷价基准（四档统一）', 1e-12);
eq(P.planBaseUnitFor(2, '0'), 0.10280, '谷价版·中级 → 谷价基准', 1e-12);
eq(P.planBaseUnitFor(4, '0'), 0.10280, '谷价版·高级 → 谷价基准', 1e-12);
eq(P.planBaseUnitFor(8, '0'), 0.10280, '谷价版·最高 → 谷价基准', 1e-12);

// ---- ② 谷价版基准 = 全峰版一半 → 同价额度 2 倍（容差 0.1%）----
//
// 标定公式 额度 = 售价 ÷ (基准 × 倍率) × 1e6。同价同档时售价与倍率约去，
// 比值 = 全峰基准 ÷ 谷价基准 = 0.20561/0.10280 ≈ 2（谷价 = 峰价 ÷ 2
// 是官方定价规则，加权线性，所以基准正好减半）。
// 期望从 planBaseUnitFor 推导而非写死：后端一调基准价不致测试失效。
const fullB = P.planBaseUnitFor(1, '100');
const valB = P.planBaseUnitFor(1, '0');
ok(fullB > 0 && valB > 0, '全峰与谷价基准都应可用');
const mult1 = P.tierMultiplier(1);
const fullTok = 100 / (fullB * mult1) * 1e6;
const valTok = 100 / (valB * mult1) * 1e6;
const ratio = valTok / fullTok;
ok(Math.abs(ratio - 2) < 0.001, '同价下谷价版额度应约为全峰版 2 倍（实际 ' + ratio.toFixed(4) + '）');

// ---- ③ 未下发谷价基准时返回 0（继承「不猜」约定）----
const noValley = Object.assign({}, DB_BASIS);
delete noValley.plan_base_unit_valley; // 模拟后端还没配谷价基准
P.setBasis(noValley);
eq(P.planBaseUnitFor(1, '0'), 0, '谷价基准未下发时返回 0（调用方降级，不得猜测）');
eq(P.planBaseUnitFor(1, '100'), 0.20561, '缺谷价基准不影响全峰版', 1e-12);

// ---- ④ 旧调用点 boolean 入参向后兼容 ----
// plan-pricing.js:225 的旧转发曾传 (mask, balanced)，planBaseUnitFor
// 改为三态后必须仍能解读 boolean：false → 全峰版，true → 均衡版。
P.setBasis(DB_BASIS);
eq(P.planBaseUnitFor(1, false), 0.20561, '旧布尔 false 入参必须等同全峰版', 1e-12);
eq(P.planBaseUnitFor(1, true), 0.17879, '旧布尔 true 入参必须等同均衡版·初级', 1e-12);
eq(P.planBaseUnitFor(8, true), 0.15416, '旧布尔 true 入参必须等同均衡版·最高', 1e-12);

// ---- 汇总 ----
if (failed > 0) {
  console.error('\n' + failed + ' 项失败，' + passed + ' 项通过');
  process.exit(1);
}
console.log('plan-pricing-quota.test.js: 全部 ' + passed + ' 项通过');