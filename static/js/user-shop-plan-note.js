/* ============================================================
   用户端 · 额度包（Token Plan）说明与价格对照
   （user-shop-plan-note.js）

   ## 为什么需要这个组件（2026-12-06）

   用户问得最多的是两件事：

     1. 「我买了包，为什么余额还在扣？」
        → 不会扣。有包时走 Token Plan 通道，余额一分不动。
     2. 「这个包为什么这么贵 / 只有这么点 token？」
        → 需要一个能自己验算的价格对照表。

   光写「按实价累计」没人看得懂，必须把算式摊开。

   ## 计算前提（与后端完全同源，不可凭感觉改）

   单价取 price_rules 的 DeepSeek Flash 峰价：
     输入 ¥1.60 / 百万 token
     输出 ¥6.40 / 百万 token
     缓存 ¥0.032 / 百万 token

   流量假设：缓存命中率 90%，输出占输入 0.55%。

   计费 token 折算（与 app/billingchannel.go 的 TokenPlanTokens 一致）：
     计费 token = 未命中输入 + 输出 + 缓存 / 10

   依赖：window.WalletCtx（T）、common.js（App）
   ============================================================ */
'use strict';

window.ShopPlanNote = (() => {
  const { T } = window.WalletCtx;

  // ---- 计算基准委托给 plan-pricing.js ----
  //
  // 公式必须只有一份：后台建包按 A 算、用户端按 B 显示，两者漂移后
  // 用户按页面上的算式验算会与真实扣费对不上，信任一次性崩塌。
  // plan-pricing.js 是纯函数模块，前后台共用。
  const P = window.PlanPricing;

  // 常量转发：本文件其余部分（文案里的峰价/谷价展示）仍需要它们
  const PEAK = P ? P.PEAK : { in: 1.6, out: 6.4, cache: 0.032 };
  const OFF = P ? P.OFF : { in: 0.8, out: 3.2, cache: 0.016 };
  const PRICE = P ? P.AVG : { in: 1.2, out: 4.8, cache: 0.024 };
  const HIT = P ? P.HIT : 0.90;
  const OUT_RATIO = P ? P.OUT_RATIO : 0.0055;

  /** 每百万原始 token 的实际成本（元） */
  function costPerMillionRaw() {
    return P ? P.costPerMillionRaw() : 0;
  }

  /** 每 1 个原始 prompt token 折成多少计费 token */
  function billingRatio() {
    return P ? P.billingRatio() : 0;
  }

  /** 按量付费折合「每百万计费 token」多少钱 */
  function paygPerMillionBilling() {
    return P ? P.paygPerMillionBilling() : 0;
  }

  /** 金额格式化（分 → 元） */
  function yuan(fen) {
    return (fen / 100).toFixed(2);
  }

  /** 数字千分位 */
  function num(n) {
    return Math.round(n).toLocaleString('en-US');
  }

  /**
   * 单个商品「买包 vs 按量」的对照数据
   *
   * @param {object} p 商品（需 price_fen 与 token_limit）
   */
  function compare(p) {
    const priceFen = +p.price_fen || 0;
    const tokens = +p.token_limit || 0;
    if (!priceFen || !tokens) return null;
    // 同样的钱走按量，能拿到多少计费 token
    const paygTokens = (priceFen / 100) / paygPerMillionBilling() * 1e6;
    const diff = tokens / paygTokens - 1;
    return { priceFen, tokens, paygTokens, diff };
  }

  /**
   * 价格对照表的 HTML
   *
   * @param {Array} items 商品列表（只取额度包，即带 token_limit 的）
   */
  function tableHTML(items) {
    const rows = (items || []).map(p => {
      const c = compare(p);
      if (!c) return '';
      // 「多 43% 的量」与「便宜 30%」是同一件事的两种说法
      // （数量比 = 1/单价比）。只给一个数字用户会怀疑，
      // 两个都给才对得上他自己按单价算的结果。
      const pct = Math.round(c.diff * 100);
      const tag = pct >= 0
        ? '<span class="pn-badge pn-good">多 ' + pct + '% 的量</span>'
        : '<span class="pn-badge pn-warn">少 ' + Math.abs(pct) + '% 的量</span>';
      return '<tr>'
        + '<td>' + T(p.name) + '</td>'
        + '<td class="pn-num">¥' + yuan(c.priceFen) + '</td>'
        + '<td class="pn-num">' + num(c.tokens) + '</td>'
        + '<td class="pn-num">' + num(c.paygTokens) + '</td>'
        + '<td class="pn-num">' + tag + '</td>'
        + '</tr>';
    }).filter(Boolean);
    if (!rows.length) return '';
    return '<table class="pn-table">'
      + '<thead><tr>'
      + '<th>额度包</th><th class="pn-num">售价</th>'
      + '<th class="pn-num">包内额度</th>'
      + '<th class="pn-num">同样的钱按量付</th>'
      + '<th class="pn-num">对比</th>'
      + '</tr></thead>'
      + '<tbody>' + rows.join('') + '</tbody>'
      + '</table>';
  }

  /** 完整说明卡片的 HTML */
  function cardHTML(items) {
    const raw = costPerMillionRaw();
    const payg = paygPerMillionBilling();
    return '<div class="pn-card">'
      + '<h3>额度包（Token Plan）怎么算的</h3>'

      + '<div class="pn-block">'
      + '<h4>1. 买了包之后，还会扣余额吗？</h4>'
      + '<p><b>不会。</b>只要你的额度包还有剩余，调用模型就只消耗包内额度，'
      + '账户余额一分不动。包用完了才回到按量扣余额（或按密钥设置直接停下）。</p>'
      + '<p class="pn-dim">额度包卡片上写的「按实价累计」只影响'
      + '<b>密钥的金额封顶记账</b>，不产生任何实际扣款——这是为了让'
      + '「密钥累计消费达到上限就停」这个保护机制按真实价值生效。</p>'
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>2. 我们按什么价格折算</h4>'
      + '<p>以 DeepSeek Flash 的<b>峰谷均价</b>为基准（元每百万 token）：'
      + '输入 ¥' + PRICE.in.toFixed(2) + ' / 输出 ¥' + PRICE.out.toFixed(2)
      + ' / 缓存 ¥' + PRICE.cache.toFixed(3) + '。</p>'
      + '<p class="pn-dim">峰价（¥' + PEAK.in.toFixed(2) + ' / ¥' + PEAK.out.toFixed(2)
      + ' / ¥' + PEAK.cache.toFixed(3) + '）与谷价（¥' + OFF.in.toFixed(2) + ' / ¥'
      + OFF.out.toFixed(2) + ' / ¥' + OFF.cache.toFixed(3) + '）各取一半——'
      + '真实调用横跨高峰与空闲时段，只按峰价算会显得比实际贵。</p>'
      + '<p>另假设缓存命中率 ' + (HIT * 100) + '%、输出占输入 '
      + (OUT_RATIO * 100).toFixed(2) + '%。</p>'
      + '<pre class="pn-calc">每百万原始 token 成本\n'
      + '  = 未命中输入 10% × ' + PRICE.in.toFixed(2) + ' = ' + (0.10 * PRICE.in).toFixed(4) + '\n'
      + '  + 缓存命中   90% × ' + PRICE.cache.toFixed(3) + ' = ' + (0.90 * PRICE.cache).toFixed(4) + '\n'
      + '  + 输出      0.55% × ' + PRICE.out.toFixed(2) + ' = ' + (OUT_RATIO * PRICE.out).toFixed(4) + '\n'
      + '  = ¥' + raw.toFixed(4) + ' / 百万原始 token</pre>'
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>3. 为什么额度数字比 token 数小</h4>'
      + '<p>额度包计的是「计费 token」，不是原始 token。缓存命中按 1/10 折算，'
      + '因为缓存命中的上游成本只有输入价的 2% 左右：</p>'
      + '<pre class="pn-calc">计费 token = 未命中输入 + 输出 + 缓存 / 10\n'
      + '每百万原始 token → ' + (billingRatio() * 1e6 / 1e4).toFixed(1) + ' 万计费 token\n'
      + '即 1 个计费 token ≈ ' + (1 / billingRatio()).toFixed(2) + ' 个原始 token</pre>'
      + '<p class="pn-dim">所以「8000 万额度」在 90% 缓存命中的编程场景下，'
      + '实际能跑约 ' + (80 / (billingRatio() * 1e6 / 1e6)).toFixed(1)
      + ' 亿原始 token——额度数字小不等于能用的量少。</p>'
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>4. 买包划算吗</h4>'
      + '<p>按量付费折合 <b>¥' + payg.toFixed(4) + ' / 百万计费 token</b>。'
      + '下表把「同样的钱买包」与「同样的钱按量付」放在一起对比：</p>'
      + tableHTML(items)
      + '<p class="pn-dim">「多 X% 的量」表示同样的钱，买包拿到的额度比按量付费多 X%；'
      + '换算成单价就是便宜 1/(1+X%)。例如「多 43%」= 单价打 7 折 = 便宜 30%。</p>'
      + '</div>'

      + '</div>';
  }

  return { cardHTML, tableHTML, compare, costPerMillionRaw, paygPerMillionBilling, billingRatio };
})();