/* ============================================================
   用户端 · 额度包说明卡的「算式区」（user-shop-plan-note-calc.js）

   从 user-shop-plan-note.js 拆出（2026-12-06）：那个文件改完 229 行，
   超过 200 目标线。按职责拆——本文件只负责「把算式摊开给用户看」，
   卡片骨架与价格对照表仍在 note 里。

   ## 为什么算式要单独一个文件

   它是整张卡里唯一**必须逐项展示中间结果**的部分（用户会拿计算器
   复算）。行数集中在它身上，而它又几乎不依赖卡片结构，拆开最自然。

   ## 价格全部来自 plan-pricing.js 的 currentBasis()

   本文件不含任何价格数字。基准未就绪时输出「加载中」而不是 0——
   显示 0 会让用户以为「按量付费免费」，那是灾难性误导。

   依赖：window.PlanPricing
   ============================================================ */
'use strict';

window.ShopPlanNoteCalc = (() => {
  /**
   * 算式区 HTML
   *
   * @returns {string} 含峰谷加权说明与逐项计算的 <pre>
   */
  function html(tierMask) {
    const P = window.PlanPricing;
    const b = P && P.currentBasis();
    if (!b) {
      return '<p class="pn-dim">换算依据加载中……刷新页面重试。</p>';
    }
    const avg = P.avgPrice();
    const raw = P.costPerMillionRaw();
    // 占比保留两位（4.4% 写成 4% 会与真实值差 10%）；整数时不带小数
    const pct = x => (Math.round(x * 10000) / 100) + '%';
    const sharePct = (b.peakShare * 100).toFixed(1);
    const restPct = (100 - +sharePct).toFixed(1);

    // 包额度标定用的是**官方峰价**加权（不是峰谷加权）：包覆盖全时段，
    // 用峰价才对得上卡片上的 token 数。这里必须与后端标定同源。
    const pk = b.peak;
    const peakRaw = (1 - b.hit - b.outRatio) * pk.input
      + b.hit * pk.cached + b.outRatio * pk.output;
    let out = '<p>以 ' + (b.model || '基准模型') + ' 的<b>官方峰价</b>为基准'
      + '（元每百万 token）：输入 ¥' + pk.input.toFixed(2)
      + ' / 输出 ¥' + pk.output.toFixed(2)
      + ' / 缓存 ¥' + pk.cached.toFixed(3) + '。</p>';
    if (b.hasOffpeak) {
      out += '<p class="pn-dim">谷价是峰价的一半：输入 ¥'
        + b.offpeak.input.toFixed(2) + ' / 输出 ¥'
        + b.offpeak.output.toFixed(2) + ' / 缓存 ¥'
        + b.offpeak.cached.toFixed(3) + '。'
        + '包额度按峰价标定（覆盖全时段，含高峰），所以用峰价才对得上卡片数字。'
        + '按量实际计费会按真实时段占比（高峰占 ' + sharePct + '%，空闲占 '
        + restPct + '%）加权，所以实际按量支出通常低于按峰价算的数。</p>';
    }
    out += '<p>另假设（三项均占全部 token，合计 100%）缓存命中率 ' + pct(b.hit) + '、输出占全部 token '
      + pct(b.outRatio) + '、未命中 ' + pct(1 - b.hit - b.outRatio) + '。</p>';
    out += '<pre class="pn-calc">每百万原始 token 的官方峰价加权\n'
      + '  = 未命中输入 ' + pct(1 - b.hit - b.outRatio) + ' × ' + pk.input.toFixed(2)
      + ' = ' + ((1 - b.hit - b.outRatio) * pk.input).toFixed(4) + '\n'
      + '  + 缓存命中   ' + pct(b.hit) + ' × ' + pk.cached.toFixed(3)
      + ' = ' + (b.hit * pk.cached).toFixed(4) + '\n'
      + '  + 输出      ' + pct(b.outRatio) + ' × ' + pk.output.toFixed(2)
      + ' = ' + (b.outRatio * pk.output).toFixed(4) + '\n'
      + '  = ¥' + peakRaw.toFixed(4) + ' / 百万原始 token</pre>';
    // 档位百分比：按量价 = 官方价 × 该档百分比（后台可改，最高 80%）。
    const tp = tierMask && P.paygTierPct ? P.paygTierPct(tierMask) : 0;
    if (tp > 0) {
      out += '<p class="pn-dim">上面是<b>官方挂牌价</b>。本站按量价还要乘'
        + '<b>档位百分比</b>（本档 ' + Math.round(tp * 100) + '%，'
        + '即官方 ' + (Math.round(tp * 1000) / 100) + ' 折；后台可改）：'
        + '本站按量价 = 官方价 × ' + Math.round(tp * 100) + '%。</p>';
    }
    return out;
  }

  return { html: html };
})();
