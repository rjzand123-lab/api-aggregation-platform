/* 充值商品「多送」标示的回归测试（node 直接跑，无需浏览器）。
   运行：node static/js/user-shop-topup-bonus.test.js。

   为什么要有：需求方明确担心「充值了结果没有多得」。页面上的数字与到账
   数字必须来自同一个来源（后端 bonus_fen），所以这里钉死三件事：
   ① 后端给了比例与金额 → 卡片写出「多送 X%」和「充 X 到账 Y」
   ② 后端没给（比例 0）→ 一个字都不显示，不许自己编「最高多送」
   ③ 加送金额一律用后端值，前端不自己乘比例 */
'use strict';
globalThis.window = globalThis;
globalThis.App = {
  esc: s => String(s == null ? '' : s).replace(/[&<>"']/g,
    c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]))
};
require('./user-shop-quota.js');
require('./user-shop-card.js');

const test = require('node:test');
const assert = require('node:assert/strict');
const C = globalThis.UserShopCard;

/** 充值商品夹具：字段与 products_public 下发的一致 */
function topup(extra) {
  return Object.assign({
    id: 749, name: '余额 10 元', kind: 'topup', price_fen: 1000, pay_fen: 1000,
    token_limit: 0, stock: 9, tier_mask: 0, remark: ''
  }, extra || {});
}

test('有加送时卡片写出比例与到账金额', () => {
  const html = C.cardHTML(topup({ bonus_percent: 1.5, bonus_fen: 15 }));
  assert.match(html, /多送/, '应出现「多送」一行');
  assert.match(html, /1\.5%/, '应写出比例 1.5%');
  assert.match(html, /充 ¥10\.00 到账 ¥10\.15/, '应写出充值金额与到账总额');
  assert.match(html, /计入充值余额/, '应写明加送进充值余额');
});

test('比例为 0 时一个字都不显示', () => {
  const html = C.cardHTML(topup({}));
  assert.doesNotMatch(html, /多送/, '没有加送就不该出现「多送」');
  assert.doesNotMatch(html, /到账/, '没有加送就不该出现到账金额');
});

test('加送金额用后端值，前端不自己乘', () => {
  // 后端说送 33 分（比例 3.33%），页面必须照它写，而不是按 1% 算出 10 分
  const html = C.cardHTML(topup({ bonus_percent: 3.33, bonus_fen: 33 }));
  assert.match(html, /充 ¥10\.00 到账 ¥10\.33/);
});
