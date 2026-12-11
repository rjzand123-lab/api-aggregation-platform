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
  function html() {
    const P = window.PlanPricing;
    const b = P && P.currentBasis();
    if (!b) {
      return '<p class="pn-dim">换算依据加载中……刷新页面重试。</p>';
    }
    const avg = P.avgPrice();
    const raw = P.costPerMillionRaw();
    const hitPct = (b.hit * 100).toFixed(0);
    // ## 未命中必须独立算（1 - 命中 - 输出），不能用 1 - 命中
    //
    // 三项互斥、和为 100%：命中 93% + 未命中 6% + 输出 1%。
    // 用 1-命中 得 7%，会把输出那 1% 重复算进未命中，导致页面上
    // 用户按公式自己复算的结果与后端算的对不上（差 6%）。
    // 这个坑在代码里已出现过 5 次，这里是第 6 处。
    const missPct = (100 - b.hit * 100 - b.outRatio * 100).toFixed(0);
    // 峰谷按**真实占比**加权，文案必须把这个比例说出来，
    // 否则用户会以为是「峰谷各半」——那是旧实现的错误口径。
    const sharePct = (b.peakShare * 100).toFixed(1);
    const restPct = (100 - +sharePct).toFixed(1);

    let out = '<p>以 ' + (b.model || '基准模型') + ' 的<b>峰谷加权价</b>为基准'
      + '（元每百万 token）：输入 ¥' + avg.input.toFixed(2)
      + ' / 输出 ¥' + avg.output.toFixed(2)
      + ' / 缓存 ¥' + avg.cache.toFixed(3) + '。</p>';
    if (b.hasOffpeak) {
      out += '<p class="pn-dim">峰价（¥' + b.peak.input.toFixed(2) + ' / ¥'
        + b.peak.output.toFixed(2) + ' / ¥' + b.peak.cached.toFixed(3)
        + '）与谷价（¥' + b.offpeak.input.toFixed(2) + ' / ¥'
        + b.offpeak.output.toFixed(2) + ' / ¥' + b.offpeak.cached.toFixed(3)
        + '）按真实时段占比加权：高峰占 ' + sharePct + '%，空闲占 '
        + restPct + '%。</p>';
    }
    out += '<p>另假设（三项均占全部 token，合计 100%）缓存命中率 ' + hitPct + '%、输出占全部 token '
      + (b.outRatio * 100).toFixed(2) + '%。</p>';
    out += '<pre class="pn-calc">每百万原始 token 成本\n'
      + '  = 未命中输入 ' + missPct + '% × ' + avg.input.toFixed(2)
      + ' = ' + ((1 - b.hit - b.outRatio) * avg.input).toFixed(4) + '\n'
      + '  + 缓存命中   ' + hitPct + '% × ' + avg.cache.toFixed(3)
      + ' = ' + (b.hit * avg.cache).toFixed(4) + '\n'
      + '  + 输出      ' + (b.outRatio * 100).toFixed(2) + '% × ' + avg.output.toFixed(2)
      + ' = ' + (b.outRatio * avg.output).toFixed(4) + '\n'
      + '  = ¥' + raw.toFixed(4) + ' / 百万原始 token</pre>';
    return out;
  }

  return { html: html };
})();
