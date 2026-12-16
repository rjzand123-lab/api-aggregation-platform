/* ============================================================
   用户端 · 额度包（Token Plan）说明卡（user-shop-plan-note.js）

   ## 为什么需要这个组件（2026-12-06）

   用户问得最多的是两件事：

     1. 「我买了包，为什么余额还在扣？」
        → 不会扣。有包时走 Token Plan 通道，余额一分不动。
     2. 「这个包为什么这么贵 / 只有这么点 token？」
        → 需要一个能自己验算的价格对照表。

   光写「按实价累计」没人看得懂，必须把算式摊开。

   ## 一个合计池（2026-12-07 重写）

   包是**单一合计池**：商品只有一个 token_limit（token 总数），
   tokens_hit/miss/out 全为 0。每次调用按
   输入（含缓存命中）+ 输出 扣减，**合计扣完才停**。
   缓存命中不打折（2026-12-07 定稿），卡上的数字就是可用 token 数。

   为什么改：2026-12-06 那版把额度拆成三项、各记各的，哪一项先用完
   就停整个包。重度缓存用户（命中率 96%+）最先撞上「命中输入额度用完」，
   而此时未命中还剩 52%、输出还剩 3%——用户看到的是「我明明还有额度
   却不能用」。一个池子没有这个死角：用多少扣多少，扣完才停。

   所以第 1、3 块整体换了口径。**历史口径已作废**（2026-12-06 那版）：
   「三项各记各的、哪一份先用完就停」「合计只在某种成色下成立」这类
   表述一句都不留，留着会把用户教成错误的用量预期。
   第 3 块的正文在 user-shop-plan-parts.js。

   ## 三个协作模块（都拆出去了，理由见各文件头）

     user-shop-plan-parts.js  第 3 块：一个合计池怎么算（token 总数公式）
     user-shop-plan-note-calc.js  按量付费的算式区（价格由后端下发）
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
        const d = await Api.call('/api/user?route=plan_pricing');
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
   * 第 3 块「一个合计池」说明
   *
   * 正文与扣减公式在 user-shop-plan-parts.js：这里只做委托，
   * 模块缺失时给一句可读的降级文案而不是空白。别把正文搬回来——
   * 两份文案迟早只有一份被改，用户会同时看到两种口径。
   */
  function poolHTML() {
    return window.ShopPlanParts
      ? window.ShopPlanParts.html()
      : '<p class="pn-dim">额度算法说明加载中……刷新页面重试。</p>';
  }

  /** 对照表：模块缺失时降级，不抛错连坐整张卡 */
  function tableHTML(items) {
    return window.ShopPlanTable
      ? window.ShopPlanTable.tableHTML(items)
      : '<p class="pn-dim">对照表加载中……刷新页面重试。</p>';
  }

  /** 完整说明卡片的 HTML */
  function cardHTML(items) {
    // 按量价要乘当前档位的百分比（官方价 × 该档百分比）；取不到档位就退回官方价。
    const tierMask = items && items.length ? (+items[0].tier_mask || 0) : 0;
    const payg = P
      ? (tierMask && P.paygPerMillionPeakFor ? P.paygPerMillionPeakFor(tierMask) : P.paygPerMillionPeak())
      : 0;
    const calc = window.ShopPlanNoteCalc;
    return '<div class="pn-card">'
      + '<h3>额度包（Token Plan）怎么算的</h3>'

      + '<div class="pn-block">'
      + '<h4>1. 买了包之后，还会扣余额吗？</h4>'
      + '<p><b>不会。</b>只要包内还有剩余额度，调用模型就只从包里扣，'
      + '账户余额一分不动。'
      + '<b>包内额度扣完，这个包才停止抵扣</b>，之后按密钥设置决定是'
      + '直接停下还是继续扣余额。</p>'
      + '<p class="pn-dim">额度包卡片上写的「按实价累计」只影响'
      + '<b>密钥的金额封顶记账</b>，不产生任何实际扣款——这是为了让'
      + '「密钥累计消费达到上限就停」这个保护机制按真实价值生效。</p>'
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>2. 按量付费怎么折算</h4>'
      + (calc ? calc.html(tierMask) : '<p class="pn-dim">换算依据加载中……</p>')
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>3. 额度是怎么扣的</h4>'
      + poolHTML()
      + '</div>'

      + '<div class="pn-block">'
      + '<h4>4. 买包和按量付费怎么比</h4>'
      + (payg > 0
        ? '<p>按量付费折合 <b>¥' + payg.toFixed(4) + ' / 百万 token</b>。'
          + '下表把「同样的钱买包」与「同样的钱按量付」放在一起对比：</p>'
          + tableHTML(items)
        : '<p class="pn-dim">换算依据加载中……刷新页面重试。</p>')
      + '<p class="pn-dim">四个档位摆的是同一组价位（9.8 / 18.9 / 38.9 / 99 元），'
      + '同样的钱、档位越高给到的额度越少——因为档位越高用的是越好、越贵的渠道。'
      + '所以<b>「省的比例」逐档递减</b>（初级最多、最高最少）。'
      + '请按上表逐档看，不要跨档套用结论。'
      + '「多 X%」= 同样的钱买包比按量付多拿 X% 的量。</p>'
      + '<p class="pn-dim">买包与你的账号档位无关：同一张卡谁买都是那个价。'
      + '各档给不同的额度，是因为它们对应不同的渠道和限速。</p>'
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
