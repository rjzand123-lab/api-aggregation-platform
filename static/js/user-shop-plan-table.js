/* ============================================================
   用户端 · 额度包「买包 vs 按量」对照表（user-shop-plan-table.js）

   ## 为什么单独一个文件（2026-12-06）

   user-shop-plan-note.js 一度到 231 行（目标线 200）。
   按职责拆：本文件只回答「同样的钱，买包和按量付哪个拿到的量多」，
   卡片骨架、额度算法说明与算式区都留在原处。

   ## 两个数为什么可比

   两边都是「token 总数」，同一量纲：

     买包 → token_limit（2026-12-07 起就是 token 总数，缓存不打折）
     按量 → 同样的钱 ÷ 按量峰价

   总数口径是「输入（含缓存命中）+ 输出」（见 internal/app/billing_tokens.go
   的 PlanTokens），与包内额度完全同源，所以可以直接相除。

   ## 对照表脚注只讲量纲与峰价

   旧版脚注还带「基准成色」那句前提（命中/未命中/输出各占多少），
   那是分项记账时代的遗留（历史口径，已作废）：那时合计数字只在
   某种成色下才成立。
   现在一个池子，token 总数就是用户实际被扣的量，不存在「名义额度」，
   那句话已删——留着会让用户以为合计还要再打个折。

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
    // ## 必须用实付价（pay_fen），不能用标价（2026-12-08）
    //
    // 跨档加价后同一档商品对不同用户是不同价（免费用户买最高档 ×2）。
    // 卡片已改成显示实付价，对照表若还按标价算，用户会看到
    // 「卡片 ¥19.60，表里 ¥9.80」——两处口径不一致比单处错更难解释。
    //
    // 缺 pay_fen 时退回 price_fen：老后端/未登录时至少还能显示。
    const priceFen = +p.pay_fen > 0 ? +p.pay_fen : (+p.price_fen || 0);
    // ## token_limit 自 2026-12-07 起就是**token 总数**（单一合计池口径）
    //
    // 历史坑（两次）：① 最初把原始 token 直接除以计费单价，量纲不同，
    // 最高包被算成「少 50% 的量」；② 修完①后又乘了一次 billingRatio，
    // 那时 token_limit 是计费 token，等于重复折算，1652 万被算成 269 万。
    // 现在 token_limit 就是原始 token 数（billingRatio 恒为 1），
    // **直接用，不再折算**。
    const billTokens = +p.token_limit || 0;
    // 峰价基准：包覆盖全时段使用，对比必须用最贵时段的价格才公平
    const payg = P ? P.paygPerMillionPeak() : 0;
    if (!priceFen || !billTokens || !payg) return null;
    const paygTokens = (priceFen / 100) / payg * 1e6;
    return {
      priceFen: priceFen,
      billTokens: billTokens,
      paygTokens: paygTokens,
      diff: billTokens / paygTokens - 1
    };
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
        + '<td class="pn-num">' + num(c.billTokens) + '</td>'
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
      + '</table>'
      + '<p class="pn-dim">两边都是 token 总数——同一个池子里扣的那个数，'
      + '输入（含缓存命中）与输出都按实际 token 全额计，'
      + '同量纲才可比。按量一侧用<b>峰价</b>计算——包覆盖全时段使用，'
      + '拿含谷价的平均价来比会显得包更贵，那不是同一件事。</p>';
  }

  return { tableHTML: tableHTML, compare: compare, yuan: yuan, num: num };
})();
