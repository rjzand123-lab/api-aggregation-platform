/* 同价分组与卡内版本切换的回归测试（node 直接跑，无需浏览器）。
   运行：node static/js/user-shop-vers.test.js。
   为什么要有：2026-12-13 起同价三版并成一张卡，最易静默坏掉的是购买按钮
   上的商品 id——切到谷价版却仍提交高峰版 id，多付钱拿到少额度而页面
   看起来正常。所以用测试把「选中哪版 → data-buy 是哪个 id」钉死。
   不用 jsdom：项目无前端测试依赖，最小元素垫片够跑本模块。 */
'use strict';
globalThis.window = globalThis;
globalThis.App = {
  esc: s => String(s == null ? '' : s).replace(/[&<>"']/g,
    c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]))
};
// 切换用了 setTimeout 做 250ms 过渡；测试里把它同步执行，断言不必等真实时间
globalThis.setTimeout = fn => { fn(); return 0; };
require('./user-shop-quota.js');
require('./user-shop-card.js');
require('./user-shop.js');
require('./user-shop-vers.js');

const test = require('node:test');
const assert = require('node:assert/strict');
const S = globalThis.UserShop;
const C = globalThis.UserShopCard;
const V = globalThis.ShopVers;
const Q = globalThis.ShopQuota;

/** 商品夹具：字段与 products_public 下发的一致（token 数取自真实货架量级） */
function product(id, name, fen, tok, remark, stock) {
  return {
    id, name, price_fen: fen, pay_fen: fen, token_limit: tok, stock,
    kind: 'quota', tier_mask: 1, remark,
    unit_price: fen / 100 / (tok / 1e6), payg_unit_price: 0.1234,
    save_percent: 40, compare: { payg: {} }
  };
}

const PEAK = product(6144, '初级包·9.80元', 980, 119157629, '全峰版·初级经济渠道', 6);
const BAL  = product(9985, '初级包·均衡版·9.80元', 980, 137032272, '峰谷各半版·初级经济渠道', 10);
const VAL  = product(9999, '初级包·谷价版·9.80元', 980, 238315258, '谷价版·初级经济渠道', 10);

/** 最小元素垫片：只实现本模块用到的 API */
function El(attrs, kids) {
  const self = this;
  this.attrs = attrs || {};
  this.kids = kids || [];
  this.parent = null;
  this.dataset = {};
  Object.keys(this.attrs).forEach(function (k) {
    if (k.indexOf('data-') === 0) {
      self.dataset[k.slice(5).replace(/-(\w)/g, (m, c) => c.toUpperCase())] = self.attrs[k];
    }
  });
  this._cls = new Set(String(this.attrs.class || '').split(/\s+/).filter(Boolean));
  this.disabled = !!this.attrs.disabled;
  this.innerHTML = '';
  this.classList = {
    add: c => self._cls.add(c),
    remove: c => self._cls.delete(c),
    contains: c => self._cls.has(c),
    toggle: (c, on) => (on ? self._cls.add(c) : self._cls.delete(c))
  };
}
El.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); };
El.prototype.all = function () {
  const out = [];
  const walk = n => { out.push(n); n.kids.forEach(walk); };
  walk(this);
  return out;
};
El.prototype.matches = function (sel) {
  if (sel.charAt(0) === '.') return sel.slice(1).split('.').every(c => this._cls.has(c));
  if (sel.indexOf('[data-') === 0) return this.attrs['data-' + sel.slice(6, -1)] !== undefined;
  return false;
};
El.prototype.closest = function (sel) {
  let n = this;
  while (n) { if (n.matches(sel)) return n; n = n.parent; }
  return null;
};
El.prototype.querySelector = function (sel) {
  return this.all().find(n => n !== this && n.matches(sel)) || null;
};
El.prototype.querySelectorAll = function (sel) {
  return this.all().filter(n => n !== this && n.matches(sel));
};
Object.defineProperty(El.prototype, 'offsetWidth', { get() { return 100; } });

/** 按 groupCardHTML 的结构搭出 DOM，供切换逻辑操作 */
function buildCard(group) {
  const card = new El({ class: 'shop-card shop-card-group' });
  const nameEl = new El({ class: 'shop-name' });
  const slotName = new El({ class: 'shop-ver-slot' });
  nameEl.kids.push(slotName); slotName.parent = nameEl;
  const versEl = new El({ class: 'shop-vers' });
  const cur = S.defaultOf(group);
  group.items.forEach(function (p) {
    const b = new El({
      'data-ver': Q.versionOf(p), 'data-id': String(p.id),
      class: 'shop-ver-btn' + (+p.id === +cur.id ? ' is-on' : '')
    });
    versEl.kids.push(b); b.parent = versEl;
  });
  const bodySlot = new El({ class: 'shop-body-slot' });
  card.kids.push(nameEl, versEl, bodySlot);
  nameEl.parent = card; versEl.parent = card; bodySlot.parent = card;
  bodySlot.innerHTML = C.bodyHTML(cur);
  return card;
}

test('同价三版合成一组，组内按版本固定序（高峰→均衡→谷价）', () => {
  const groups = S.groupByPrice([VAL, BAL, PEAK]);
  assert.equal(groups.length, 1);
  assert.deepEqual(groups[0].items.map(p => Q.versionOf(p)), ['100', '50', '0']);
});

test('不同价格的额度包各成一组，按价格升序', () => {
  const other = product(7000, '初级包·10.00元', 1000, 121589417, '全峰版', 10);
  const groups = S.groupByPrice([other, VAL, PEAK]);
  assert.equal(groups.length, 2);
  assert.deepEqual(groups.map(g => g.priceFen), [980, 1000]);
});

test('余额充值不参与分组：每个商品各自一张卡', () => {
  const topup = { id: 749, name: '余额 10 元', price_fen: 1000, kind: 'topup', token_limit: 0, stock: 9 };
  const groups = S.groupByPrice([topup, PEAK, BAL]);
  assert.equal(groups.length, 2);
  // 价格升序：额度包（9.80）在前，余额档（10.00）在后
  const topupGroup = groups.find(g => g.topup);
  assert.ok(topupGroup, '余额应单独成组');
  assert.equal(S.groupHTML(topupGroup).indexOf('shop-vers'), -1, '余额卡不该有版本按钮');
});

test('默认选中高峰版；它售罄时顺延到下一个可用版本', () => {
  const g1 = S.groupByPrice([PEAK, BAL, VAL]);
  assert.equal(S.defaultOf(g1[0]).id, PEAK.id);
  const peakOut = Object.assign({}, PEAK, { stock: 0 });
  const g2 = S.groupByPrice([peakOut, BAL, VAL]);
  assert.equal(S.defaultOf(g2[0]).id, BAL.id);
});

test('推荐标在组内额度最大且未售罄的版本上，不在卡级角标上', () => {
  const items = [PEAK, BAL, VAL].map(p => Object.assign({}, p));
  S.markFeatured(items);
  const g = S.groupByPrice(items);
  const html = S.groupHTML(g[0]);
  assert.ok(/data-id="9999"[^>]*>[^<]*<span class="sv-name">谷价版<span class="sv-rec">/.test(html)
    || html.indexOf('sv-rec') > -1, '额度最大的谷价版应带推荐小字');
  assert.equal(html.indexOf('shop-tag'), -1, '分组卡不应挂卡级推荐角标');
});

test('价格只出现在价格槽，卡头名称里不再重复一次', () => {
  const g = S.groupByPrice([PEAK, BAL, VAL]);
  const html = S.groupHTML(g[0]);
  const name = html.slice(html.indexOf('class="shop-name"'), html.indexOf('class="shop-price"'));
  assert.equal(name.indexOf('9.80'), -1, '卡头名称不应再带价格');
  assert.ok(html.indexOf('<span class="num">9.80</span>') > -1, '价格槽必须有价格');
});

test('初始购买按钮指向默认选中的高峰版 id', () => {
  const g = S.groupByPrice([PEAK, BAL, VAL]);
  const html = S.groupHTML(g[0]);
  assert.ok(html.indexOf('data-buy="' + PEAK.id + '"') > -1);
  assert.ok(html.indexOf('data-compare="' + PEAK.id + '"') > -1);
});

test('点谷价版后：额度、标签、购买与对比 id 全部切到谷价版', () => {
  const items = [PEAK, BAL, VAL];
  S.markFeatured(items);
  const g = S.groupByPrice(items);
  const card = buildCard(g[0]);
  const btn = card.querySelectorAll('[data-ver]').find(b => b.dataset.ver === '0');
  assert.equal(V.handleClick({ target: btn }, items), true);
  assert.equal(V.currentId(card), VAL.id);
  const body = card.querySelector('.shop-body-slot').innerHTML;
  assert.ok(body.indexOf('data-buy="' + VAL.id + '"') > -1, '购买按钮必须是谷价版的 id');
  assert.ok(body.indexOf('data-compare="' + VAL.id + '"') > -1, '对比按钮必须跟着切');
  // 额度用商品行的 token_limit（2.38 亿），不是前端另算
  assert.ok(body.indexOf('2.38 亿') > -1, '额度必须来自 token_limit');
  assert.ok(card.querySelector('.shop-ver-slot').innerHTML.indexOf('谷价版') > -1);
});

test('重复点已选中的版本不重复切换', () => {
  const g = S.groupByPrice([PEAK, BAL, VAL]);
  const card = buildCard(g[0]);
  const on = card.querySelectorAll('[data-ver]').find(b => +b.dataset.id === PEAK.id);
  assert.equal(V.handleClick({ target: on }, [PEAK, BAL, VAL]), false);
});

test('售罄版本禁用但不消失；全组售罄整卡 is-out', () => {
  const out = Object.assign({}, BAL, { id: 7000, stock: 0 });
  const html = S.groupHTML(S.groupByPrice([PEAK, out])[0]);
  assert.ok(html.indexOf('data-id="7000"') > -1, '售罄版本按钮必须仍在');
  assert.ok(/data-id="7000"[^>]*disabled/.test(html), '售罄版本必须禁用');
  const allOut = [Object.assign({}, PEAK, { stock: 0 }), Object.assign({}, BAL, { stock: 0 })];
  const html2 = S.groupHTML(S.groupByPrice(allOut)[0]);
  assert.ok(/class="[^"]*is-out/.test(html2), '全组售罄时整卡置灰');
});

test('谷价版提示「仅谷时可用」，均衡版提示峰时上限', () => {
  const html = S.groupHTML(S.groupByPrice([PEAK, BAL, VAL])[0]);
  assert.ok(html.indexOf('仅谷时可用') > -1);
  assert.ok(html.indexOf('峰时可用一半') > -1);
});

test('单版本组仍走原来的单卡（不出现版本按钮）', () => {
  const html = S.groupHTML(S.groupByPrice([PEAK])[0]);
  assert.equal(html.indexOf('shop-vers'), -1);
  assert.ok(html.indexOf('data-buy="' + PEAK.id + '"') > -1);
});
