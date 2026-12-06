/* ============================================================
   用户端 · 额度包「买包 vs 按量」对照表（user-shop-plan-table.js）

   ## 为什么单独一个文件（2026-12-06）

   user-shop-plan-note.js 重写三项独立扣减后到 231 行（目标线 200）。
   按职责拆：本文件只回答「同样的钱，买包和按量付哪个拿到的量多」，
   卡片骨架、分项说明与算式区都留在原处。

   ## 两个数为什么可比（以及哪里不可比）

   两边都是「等价计费 token」：

     买包 → token_limit（分项商品是三项之和的镜像）
     按量 → 同样的钱 ÷ 按量单价

   同量纲才能相除。但「三项之和」只在**基准成色**（命中 90% /
   未命中 8.5% / 输出 1.5%）下等于实际能跑的原始 token——纯输出
   用户实际只能用到 1.5%。所以表头写「名义合计额度」而不是
   「包内额度」，表下必须带那句前提，否则用户会按合计规划用量。

   依赖：window.WalletCtx（T）、window.PlanPricing
   ============================================================ */
'use strict';

window.ShopPlanTable = (() => {
  const { T } = window.WalletCtx;
  const P = window.PlanPricing;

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
   * @returns {object|null} 缺价或缺额度时返回 null（不编数字）
   */
  function compare(p) {
    const priceFen = +p.price_fen || 0;
    const tokens = +p.token_limit || 0;
    const payg = P ? P.paygPerMillionBilling() : 0;
    if (!priceFen || !tokens || !payg) return null;
    const paygTokens = (priceFen / 100) / payg * 1e6;
    return { priceFen: priceFen, tokens: tokens, paygTokens: paygTokens, diff: tokens / paygTokens - 1 };
  }

  /**
   * 对照表 HTML（无可用商品时返回空串）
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
      + '<th class="pn-num">名义合计额度</th>'
      + '<th class="pn-num">同样的钱按量付</th>'
      + '<th class="pn-num">对比</th>'
      + '</tr></thead>'
      + '<tbody>' + rows.join('') + '</tbody>'
      + '</table>'
      + '<p class="pn-dim">「名义合计额度」= 三项额度相加，'
      + '只在基准成色（命中 90% / 未命中 8.5% / 输出 1.5%）下'
      + '才等于实际能跑的原始 token；用法偏离这个比例时，'
      + '按最先用完的那一项算。</p>';
  }

  return { tableHTML: tableHTML, compare: compare, yuan: yuan, num: num };
})();
