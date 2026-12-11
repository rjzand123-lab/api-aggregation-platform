/* 对比计算边界测试：node --test static/js/user-shop-compare-calc.test.js */
'use strict';
globalThis.window = globalThis;
require('./user-shop-compare-calc.js');
const test = require('node:test');
const assert = require('node:assert/strict');
const Calc = globalThis.ShopCompareCalc;

const FX = 6.6721;
const official = {
  peak_cached: 0.006 * FX, peak_input: 0.30 * FX, peak_output: 1.20 * FX,
  off_cached: 0.003 * FX, off_input: 0.15 * FX, off_output: 0.60 * FX,
  has_offpeak: true, model: 'deepseek-flash', cross_factor: 1,
};
const payg = Object.assign({}, official);
['peak_cached', 'peak_input', 'peak_output', 'off_cached', 'off_input', 'off_output']
  .forEach(k => { payg[k] *= 0.8; });

function product(mask, version, q) {
  // version: '0' 谷价版 / '50' 均衡版 / '100' 全峰版（null 时问 mask 传 boolean 的旧调用）
  const ver = (version === true || version === false) ? (version ? '50' : '100') : version;
  return {
    id: mask, name: '测试包', pay_fen: 1000, token_limit: q,
    compare: {
      payg, official, version: ver, fx: FX,
      default_hit: 0.97, default_out: 0.005, max_out: 0.006,
    },
  };
}

test('三项占比、金额与可购量计算正确', () => {
  const r = Calc.calculate(product(1, false, 120000000), 97, 0.5);
  assert.equal(r.error, undefined);
  assert.ok(Math.abs(r.miss - 0.025) < 1e-12);
  assert.ok(Math.abs(r.yuan - 10) < 1e-12);
  assert.ok(r.qOfficial > 0 && r.qPayg > r.qOfficial);
  assert.ok(r.packUnit > 0);
});

test('四档、两种版本在默认结构下都满足 套餐 > 按量 > 官方', () => {
  const B = { 1: 0.20561, 2: 0.20561, 4: 0.20561, 8: 0.20561 };
  const RB = { 1: 0.4, 2: 0.41, 4: 0.466, 8: 0.477 };
  for (const mask of [1, 2, 4, 8]) {
    for (const balanced of [false, true]) {
      const base = balanced ? (mask <= 2 ? 0.17879 : 0.15416) : B[mask];
      const q = Math.round(10 / (base * RB[mask]) * 1e6);
      const r = Calc.calculate(product(mask, balanced, q), 97, 0.5);
      assert.equal(r.error, undefined, `mask=${mask} balanced=${balanced}`);
      assert.ok(r.packGtPayg, `套餐应多于按量 mask=${mask} balanced=${balanced}`);
      assert.ok(r.paygGtOfficial, `按量应多于官方 mask=${mask} balanced=${balanced}`);
      assert.equal(r.balanced, balanced);
    }
  }
});

test('谷价版：按全谷价口径，套餐 > 按量 > 官方，peakCap=0', () => {
  const B = { 1: 0.20561, 2: 0.20561, 4: 0.20561, 8: 0.20561 };
  const RB = { 1: 0.4, 2: 0.41, 4: 0.466, 8: 0.477 };
  for (const mask of [1, 2, 4, 8]) {
    // 谷价版四档统一用谷价基准 0.10280（与后端 PlanBaseUnitByVersion("0") 同源）
    const q = Math.round(10 / (0.10280 * RB[mask]) * 1e6);
    const r = Calc.calculate(product(mask, '0', q), 97, 0.5);
    assert.equal(r.error, undefined, `mask=${mask} valley`);
    assert.ok(r.packGtPayg, `谷价版套餐应多于按量 mask=${mask}`);
    assert.ok(r.paygGtOfficial, `谷价版按量应多于官方 mask=${mask}`);
    assert.ok(r.packGtOfficial, `谷价版套餐应多于官方 mask=${mask}`);
    assert.equal(r.valley, true, 'valley 标记应为 true');
    assert.equal(r.balanced, false, '谷价版不应标记 balanced');
    assert.equal(r.peakCap, 0, '谷价版峰时上限应为 0（高峰时段完全不能用）');
  }
  // 口径验证：谷价版加权单价必须等于「三项全部用谷价」（payg 已是官方 ×0.8，
  // 不要再次乘 0.8——上次就写重了：官方 0.30×FX×0.8 才是 payg.off_input）
  const r = Calc.calculate(product(1, '0', 100000000), 97, 0.5);
  const miss = 0.025;
  const wantValley = 0.97 * payg.off_cached + miss * payg.off_input + 0.005 * payg.off_output;
  assert.ok(Math.abs(r.paygUnit - wantValley) < 1e-12, '谷价版按量单价必须按全谷价');
  // 峰谷各半 ≠ 全谷价：两者不能相等（否则口径发混了）
  const rBal = Calc.calculate(product(1, '50', 100000000), 97, 0.5);
  assert.ok(Math.abs(r.paygUnit - rBal.paygUnit) > 1e-9,
    '谷价版与均衡版单价必须不同（全谷价 vs 峰谷各半）');
});

test('谷价版 peakCap 为 0，均衡版为一半，全峰版为 null', () => {
  const q = 120000000;
  const r0 = Calc.calculate(product(1, '0', q), 97, 0.5);
  const r50 = Calc.calculate(product(1, '50', q), 97, 0.5);
  const r100 = Calc.calculate(product(1, '100', q), 97, 0.5);
  assert.equal(r0.peakCap, 0, '谷价版 peakCap = 0');
  assert.equal(r50.peakCap, q / 2, '均衡版 peakCap = 总量一半');
  assert.equal(r100.peakCap, null, '全峰版 peakCap = null（不适用）');
});

test('跨档倍数只影响「你的实际按量价」，不污染同档主对比', () => {
  const p1 = product(8, false, 200000000);
  const r1 = Calc.calculate(p1, 97, 0.5);
  p1.compare.payg = Object.assign({}, payg, { your_cross_factor: 1.24 });
  const r2 = Calc.calculate(p1, 97, 0.5);
  assert.equal(r2.paygUnit, r1.paygUnit);
  assert.equal(r2.qPayg, r1.qPayg);
  assert.ok(Math.abs(r2.yourPaygUnit - r1.paygUnit * 1.24) < 1e-12);
  assert.ok(Math.abs(r2.qYourPayg - r1.qPayg / 1.24) < 1e-6);
});

test('非法占比必须报错，不能算出负数未命中或免费额度', () => {
  const p = product(1, false, 120000000);
  assert.match(Calc.calculate(p, 100, 0.5).error, /不能超过|只能等于/);
  assert.match(Calc.calculate(p, 97, 0.7).error, /0～0.6%/);
  assert.match(Calc.calculate(p, -1, 0.5).error, /0～100/);
  assert.match(Calc.calculate(p, 'abc', 0.5).error, /0～100/);
  assert.match(Calc.calculate(p, 97, -0.1).error, /0～0.6%/);
});

test('未配置谷价时，均衡版不得把缺失谷价当 0 元', () => {
  const noOff = Object.assign({}, payg, { has_offpeak: false });
  noOff.off_input = 0; noOff.off_cached = 0; noOff.off_output = 0;
  const p = product(1, true, 120000000);
  p.compare.payg = noOff;
  const a = Calc.unitPrice(noOff, 0.97, 0.005, false);
  const b = Calc.unitPrice(noOff, 0.97, 0.005, true);
  assert.ok(Math.abs(a - b) < 1e-12);
});
