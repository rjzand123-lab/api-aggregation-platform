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

function product(mask, balanced, q) {
  return {
    id: mask, name: '测试包', pay_fen: 1000, token_limit: q,
    compare: {
      payg, official, version: balanced ? '50' : '100', fx: FX,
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
