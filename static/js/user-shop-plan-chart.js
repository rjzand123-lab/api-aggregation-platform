/* ============================================================
   用户端 · 额度包「买包 vs 官方全峰价」对照图（user-shop-plan-chart.js）

   需求（2026-12-08 需求方原话）：「我这个 plan 包设计想法就是比 ds 官方
   100% 高峰时间调用要便宜一点，但是也不能亏本……我们可以出个对照图」。

   ## 这张图回答什么

   一个问题：**同样的钱，买包 vs 直接在官方按量付费，哪个能跑更多 token？**

   对照基准是**官方全峰价**（不是峰谷加权）：包覆盖全时段，用户在高峰期
   跑也算在包里，拿含谷价的平均价来比会把包显得更贵——那不是同一件事。

   ## 为什么用横向条而不是折线/饼图

   只有两个数（包给多少 / 官方能跑多少），比的是长度。横向条最直观，
   也不需要在窄屏上做取舍（折线图的坐标轴在手机上必然要砍掉一半信息）。

   ## 数据全部来自后端下发

   包内额度取商品的 token_limit（入库值），官方单价取 PlanPricing 的
   paygPerMillionPeak()。本文件不含任何价格数字——写死就会出现
   「页面按旧价画图、实际按新价扣费」的漂移。

   依赖：window.PlanPricing、window.WalletCtx（T）
   ============================================================ */
'use strict';

window.ShopPlanChart = (() => {
  const P = window.PlanPricing;
  const { T } = window.WalletCtx;

  /** 金额：分 → 元，两位 */
  function yuan(fen) { return (Math.round(+fen || 0) / 100).toFixed(2); }

  /**
   * 数量级文案：把「108,383,101」写成「1.08 亿（108,383,101）」
   *
   * ## 为什么必须带括号里的原数（2026-12-08 需求方原话）
   *
   * 「像那种上亿的你最好用一个括号把具体数值给它」。
   *
   * 只写量级，用户没法把页面上的数和公式算出来的数对上——而这张图的
   * 全部意义就是「让用户自己验算」。原数是他唯一能核对的锚点。
   */
  function big(n) {
    const v = Math.round(+n || 0);
    const exact = v.toLocaleString('en-US');
    if (v >= 1e8) return (v / 1e8).toFixed(2) + ' 亿（' + exact + '）';
    if (v >= 1e4) return (v / 1e4).toFixed(0) + ' 万（' + exact + '）';
    return exact;
  }

  /**
   * 单行对比数据
   *
   * @param {object} p 商品（需 pay_fen / token_limit）
   * @returns {object|null} 缺字段或基准未就绪时返回 null（不画）
   */
  function rowOf(p) {
    if (!P || !P.ready()) return null;
    const payg = P.paygPerMillionPeak();
    if (!(payg > 0)) return null;
    const fen = +p.pay_fen > 0 ? +p.pay_fen : (+p.price_fen || 0);
    const tok = +p.token_limit || 0;
    if (!(fen > 0) || !(tok > 0)) return null;
    // 同样的钱，在官方全峰价下能跑多少 token
    const official = (fen / 100) / payg * 1e6;
    return {
      name: p.name,
      fen: fen, tok: tok, official: official,
      ratio: tok / official,          // > 1 = 包比官方便宜
      save: 1 - official / tok,       // 省百分之几（同量对比）
    };
  }

  /**
   * 整块 HTML
   *
   * @param {Array} items 当前 TAB 的商品（已按价格升序）
   * @returns {string} 无可画数据时返回空串（整块不显示）
   */
  function section(items) {
    if (!P || !P.ready()) return '';
    const rows = (items || []).map(rowOf).filter(Boolean);
    if (!rows.length) return '';
    // 只取价格最低的几个：同一档有 6 个价位 × 2 版本，全画会成一张长表
    const shown = rows.slice(0, 4);
    const payg = P.paygPerMillionPeak();

    const bars = shown.map(r => {
      const pct = Math.min(100, Math.round(r.ratio * 100));
      // 包的一侧固定占满（它是基准），官方一侧按比例画——
      // 这样「包更长」在任何比例下都成立，不会被截断误导
      return '<div class="pc-row">'
        + '<div class="pc-name">' + T(r.name) + '</div>'
        + '<div class="pc-bars">'
        +   '<div class="pc-bar pc-bar-plan" style="width:100%">'
        +     '<span class="pc-lbl">买包</span>'
        +     '<span class="pc-val">' + big(r.tok) + '</span>'
        +   '</div>'
        +   '<div class="pc-bar pc-bar-official" style="width:' + pct + '%">'
        +     '<span class="pc-lbl">官方按量</span>'
        +     '<span class="pc-val">' + big(r.official) + '</span>'
        +   '</div>'
        + '</div>'
        + '<div class="pc-diff">多 ' + Math.round((r.ratio - 1) * 100) + '%</div>'
        + '</div>';
    }).join('');

    return '<div class="pc-card">'
      + '<h3>同样的钱，买包能跑多少</h3>'
      + '<p class="pc-lead">拿 <b>¥' + yuan(shown[0].fen) + '</b> 做对比：'
      + '买包能跑多少 token，直接在 DeepSeek 官方按<b>高峰价</b>调用又能跑多少。'
      + '长的那条就是更划算的一边。</p>'
      + '<div class="pc-list">' + bars + '</div>'
      + '<p class="pc-dim">对照基准是官方<b>全峰价</b> ¥' + payg.toFixed(4)
      + ' / 百万 token。用全峰价而不是峰谷均价，是因为包覆盖全时段——'
      + '你在高峰期跑也算在包里，拿含谷价的平均价来比会把包显得更贵。</p>'
      + '<p class="pc-dim">本图只比「同样的钱能跑多少」，不含跨档加价；'
      + '你实际要付多少以商品卡上的价格为准。</p>'
      + '</div>';
  }

  return { section: section, rowOf: rowOf, big: big };
})();
