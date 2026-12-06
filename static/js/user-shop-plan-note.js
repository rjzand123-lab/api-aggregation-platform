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

   ## 价格从哪来（2026-12-06 改造）

   旧版本转发 plan-pricing.js 的 PEAK/OFF 常量，而那两个常量是写死的
   Flash 旧价（1.6/6.4/0.032）。price_rules 改成八折后，卡片上的数字
   与实际扣费漂移 15.4%。

   现在全部取自 plan-pricing.js 的 currentBasis()，而它又由后端
   GET ?route=plan_pricing 下发（见 app/planpricing.go）。
   本文件**不含任何价格数字**。算式区在 user-shop-plan-note-calc.js。

   ## 基准未就绪时怎么办

   显示「换算依据加载中」而不是显示 0 或旧价。preload() 由
   user-shop-page.js 在渲染前 await；网络失败时降级态才是正确行为
   （宁可不展示，不给错数）。

   依赖：window.WalletCtx（T）、window.PlanPricing、
         window.ShopPlanNoteCalc、common.js（Api）
   ============================================================ */
'use strict';

window.ShopPlanNote = (() => {
  const { T } = window.WalletCtx;

  // 公式与基准都委托给 plan-pricing.js：
  // 后台建包按 A 算、用户端按 B 显示，两者漂移后用户按页面上的算式
  // 验算会与真实扣费对不上，信任一次性崩塌。
  const P = window.PlanPricing;

  let loading = null;

  /**
   * 拉取并注入定价基准（幂等：并发调用共用同一个请求）
   *
   * @returns {Promise<boolean>} 是否拿到可用基准
   *
   * 失败不抛错：说明卡是辅助信息，拉不到就不展示算式，
   * 不能让整个购买页因为一个说明模块而空白。
   */
  function preload() {
    if (!P) return Promise.resolve(false);
    if (P.ready()) return Promise.resolve(true);
    if (loading) return loading;
    loading = (async () => {
      try {
        const d = await Api.call('/api/user.php?route=plan_pricing');
        return P.setBasis(d);
      } catch (e) {
        return false;
      } finally {
        loading = null;
      }
    })();
    return loading;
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
    const payg = P ? P.paygPerMillionBilling() : 0;
    if (!priceFen || !tokens || !payg) return null;
    // 同样的钱走按量，能拿到多少计费 token
    const paygTokens = (priceFen / 100) / payg * 1e6;
    return { priceFen: priceFen, tokens: tokens, paygTokens: paygTokens, diff: tokens / paygTokens - 1 };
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

  /** 第 3 块的「计费 token 换算」算式 */
  function ratioHTML() {
    const br = P ? P.billingRatio() : 0;
    if (br <= 0) {
      return '<pre class="pn-calc">计费 token = 未命中输入 + 输出 + 缓存 / 10\n'
        + '（换算依据加载中）</pre>';
    }
    return '<pre class="pn-calc">计费 token = 未命中输入 + 输出 + 缓存 / 10\n'
      + '每百万原始 token → ' + (br * 1e6 / 1e4).toFixed(1) + ' 万计费 token\n'
      + '即 1 个计费 token ≈ ' + (1 / br).toFixed(2) + ' 个原始 token</pre>';
  }

  /** 完整说明卡片的 HTML */
  function cardHTML(items) {
    const payg = P ? P.paygPerMillionBilling() : 0;
    const calc = window.ShopPlanNoteCalc;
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
      + (calc ? calc.html() : '<p class="pn-dim">换算依据加载中……</p>')
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>3. 为什么额度数字比 token 数小</h4>'
      + '<p>额度包计的是「计费 token」，不是原始 token。缓存命中按 1/10 折算，'
      + '因为缓存命中的上游成本远低于输入价：</p>'
      + ratioHTML()
      + '<p class="pn-dim">所以「8000 万额度」在编程场景的高缓存命中下，'
      + '实际能跑的原始 token 远多于额度数字——额度数字小不等于能用的量少。</p>'
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>4. 买包划算吗</h4>'
      + (payg > 0
        ? '<p>按量付费折合 <b>¥' + payg.toFixed(4) + ' / 百万计费 token</b>。'
          + '下表把「同样的钱买包」与「同样的钱按量付」放在一起对比：</p>'
          + tableHTML(items)
        : '<p class="pn-dim">换算依据加载中……刷新页面重试。</p>')
      + '<p class="pn-dim">「多 X% 的量」表示同样的钱，买包拿到的额度比按量付费多 X%；'
      + '换算成单价就是便宜 1/(1+X%)。例如「多 43%」= 单价打 7 折 = 便宜 30%。</p>'
      + '</div>'

      + '</div>';
  }

  return {
    preload: preload,
    cardHTML: cardHTML,
    tableHTML: tableHTML,
    compare: compare,
    costPerMillionRaw: function () { return P ? P.costPerMillionRaw() : 0; },
    paygPerMillionBilling: function () { return P ? P.paygPerMillionBilling() : 0; },
    billingRatio: function () { return P ? P.billingRatio() : 0; },
  };
})();
