/* ============================================================
   用户端 · 额度包（Token Plan）说明卡（user-shop-plan-note.js）

   ## 为什么需要这个组件（2026-12-06）

   用户问得最多的是两件事：

     1. 「我买了包，为什么余额还在扣？」
        → 不会扣。有包时走 Token Plan 通道，余额一分不动。
     2. 「这个包为什么这么贵 / 只有这么点 token？」
        → 需要一个能自己验算的价格对照表。

   光写「按实价累计」没人看得懂，必须把算式摊开。

   ## 三项独立扣减（2026-12-06 重写）

   包已改为**分项额度**：命中输入 / 未命中输入 / 输出 各一份额度，
   独立扣减，任一项用完即停，三项之间不能互相挪用。

   所以第 3 块整体换了口径。旧文案是「计费 token = 未命中输入 + 输出
   + 缓存 / 10」——那是单列时代的三项折一，留着会让用户以为额度是
   一个大池子，用完一项还能从别的项里借。第 1、3、4 块里所有
   「总额度」式表述也同步改了：任何合计数字都只在基准成色
   （90% / 8.5% / 1.5%）下成立，纯输出场景只剩 1.5%。

   ## 三个协作模块（都拆出去了，理由见各文件头）

     user-shop-plan-parts.js  三项说明 + Plan 分项售价（产品定价常量）
     user-shop-plan-calc.js   按量付费的算式区（价格由后端下发）
     user-shop-plan-table.js  买包 vs 按量对照表

   本文件只拼卡片骨架。按量挂牌价由后端 GET ?route=plan_pricing 下发
   （见 app/planpricing.go），本文件不含任何按量价格数字。

   ## 基准未就绪时怎么办

   显示「换算依据加载中」而不是显示 0 或旧价。preload() 由
   user-shop-page.js 在渲染前 await；网络失败时降级态才是正确行为
   （宁可不展示，不给错数）。

   依赖：window.PlanPricing、window.ShopPlanParts、window.ShopPlanNoteCalc、
         window.ShopPlanTable、common.js（Api）

   不依赖 WalletCtx：对照表拆出后本文件不再做商品名翻译（T 在
   user-shop-plan-table.js 里用），少一个顶层解构就少一种「加载顺序
   反了就整块崩」的失败模式。
   ============================================================ */
'use strict';

window.ShopPlanNote = (() => {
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

  /**
   * 第 3 块的「三项独立扣减」说明（2026-12-06 重写）
   *
   * 原文案是「计费 token = 未命中输入 + 输出 + 缓存 / 10」——旧的单列口径。
   * 现在三项各自独立扣减、任一项用完即停，那个公式已经不成立，留着会让
   * 用户以为三项可以互相挪用（实际那一下就被拦住）。
   *
   * 正文与单价表在 user-shop-plan-parts.js：这里只做委托，
   * 模块缺失时给一句可读的降级文案而不是空白。
   */
  function ratioHTML() {
    return window.ShopPlanParts
      ? window.ShopPlanParts.html()
      : '<p class="pn-dim">三项额度说明加载中……刷新页面重试。</p>';
  }

  /** 对照表：模块缺失时降级，不抛错连坐整张卡 */
  function tableHTML(items) {
    return window.ShopPlanTable
      ? window.ShopPlanTable.tableHTML(items)
      : '<p class="pn-dim">对照表加载中……刷新页面重试。</p>';
  }

  /** 完整说明卡片的 HTML */
  function cardHTML(items) {
    // 用峰价而非峰谷加权价对比：包覆盖全时段（含高峰），拿加权价当基准
    // 会让包显得比按量贵，那不是同一件事（见 plan-pricing.js 的说明）。
    const payg = P ? P.paygPerMillionPeak() : 0;
    const calc = window.ShopPlanNoteCalc;
    return '<div class="pn-card">'
      + '<h3>额度包（Token Plan）怎么算的</h3>'

      + '<div class="pn-block">'
      + '<h4>1. 买了包之后，还会扣余额吗？</h4>'
      + '<p><b>不会。</b>只要你的额度包三项额度都还有剩余，调用模型就只消耗'
      + '包内对应的那一项，账户余额一分不动。'
      + '<b>三项里任意一项用完，这个包就停止抵扣</b>，之后才按密钥设置'
      + '决定是直接停下还是继续扣余额。</p>'
      + '<p class="pn-dim">额度包卡片上写的「按实价累计」只影响'
      + '<b>密钥的金额封顶记账</b>，不产生任何实际扣款——这是为了让'
      + '「密钥累计消费达到上限就停」这个保护机制按真实价值生效。</p>'
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>2. 按量付费怎么折算</h4>'
      + (calc ? calc.html() : '<p class="pn-dim">换算依据加载中……</p>')
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>3. 三项额度为什么不是同一个数</h4>'
      + ratioHTML()
      + '<p class="pn-dim">所以「名义合计额度」只在基准成色（命中 90% / '
      + '未命中 8.5% / 输出 1.5%）下等于实际能跑的原始 token；'
      + '几乎只跑输出、不喂上下文的用法，实际只能用到合计的 1.5% 左右。'
      + '请按三项各自的额度规划用量，不要只看合计数字。</p>'
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>4. 买包和按量付费怎么比</h4>'
      + (payg > 0
        ? '<p>按量付费折合 <b>¥' + payg.toFixed(4) + ' / 百万计费 token</b>。'
          + '下表把「同样的钱买包」与「同样的钱按量付」放在一起对比：</p>'
          + tableHTML(items)
        : '<p class="pn-dim">换算依据加载中……刷新页面重试。</p>')
      + '<p class="pn-dim">各档位不是同一个价：档位越高（渠道越好、限速越宽），'
      + '同样的钱能买到的额度越少，所以对比结果会因档位而异，'
      + '<b>可能多也可能少</b>。请按上表逐档看，不要跨档套用结论。'
      + '「多 X%」= 同样的钱买包比按量付多拿 X% 的量。</p>'
      + '</div>'

      + '</div>';
  }

  return {
    preload: preload,
    cardHTML: cardHTML,
    tableHTML: tableHTML,
    compare: function (p) {
      return window.ShopPlanTable ? window.ShopPlanTable.compare(p) : null;
    },
    costPerMillionRaw: function () { return P ? P.costPerMillionRaw() : 0; },
    paygPerMillionBilling: function () { return P ? P.paygPerMillionBilling() : 0; },
    paygPerMillionPeak: function () { return P ? P.paygPerMillionPeak() : 0; },
    billingRatio: function () { return P ? P.billingRatio() : 0; },
  };
})();
