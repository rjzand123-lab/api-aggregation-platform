/* ============================================================
   用户端 · 购买商品页 · 余额条与 TAB 面板 HTML（user-shop-panel.js）
   职责：当前 TAB 面板的拼装——余额条、提示语、自定义充值入口、重看定价/
         退款规则两个常驻链接、商品卡片网格、额度包说明卡。
         只拼字符串，不发请求；当前 TAB 与已分组的商品由调用方传入
         （本文件不持有页面状态，切 TAB 的状态在 user-shop-page.js）。
   关联：从 user-shop-page.js 拆出（原文件 216 行，200 目标线之上）。
         那边管「拉数据 → 切 TAB → 绑事件 → 失败态」，是流程与状态；
         这里是「一块面板长什么样」，是纯格式化，两者可分别读通。
         TAB 条 HTML 与卡片 HTML 在 user-shop.js（同样是纯格式化模块）。
   依赖：window.UserShop（esc / TABS / cardHTML）、window.WalletCtx.money、
         window.UserShopCustom、window.ShopPlanNote、window.PricingNotice、
         window.ShopNotice（后四者缺失时对应区块返回空串，不影响其余内容）
   ============================================================ */
'use strict';

window.UserShopPanel = (() => {
  const S = window.UserShop;
  // W = WalletCtx：余额用它 money（接受元），与 S.money（分→元）区分
  const W = window.WalletCtx;
  // Q = ShopQuota（user-shop-quota.js 导出）。
  //
  // 2026-12-08 修「页面渲染出错：Q is not defined」：本文件在 panelHTML 的
  // 同价排序里用了 Q.isBalanced，但从未声明过 Q —— 只在注释里说「用
  // Q.isBalanced」。整块在第一次渲染时就抛 ReferenceError，表现为购买页
  // 只剩一句「加载中…」。声明放在模块顶层（与 S/W 同处），并保留下方
  // 调用点的空值判断：脚本顺序错时只是排序退化，不再整页崩。
  const Q = window.ShopQuota || null;

  /** 余额条：balance 本身是元，不能用 S.money（分→元），price_fen 才是分 */
  function balanceHTML(bal) {
    return '<div class="shop-balance">'
      + '<span>当前余额 <b>¥' + W.money(bal, 2) + '</b></span>'
      + '<a href="wallet.html">去钱包充值 →</a>'
      + '</div>';
  }

  // TAB 条 HTML 在 user-shop.js（纯格式化模块，无状态、不发请求）

  /** 自定义金额充值（只在余额 TAB 出现；模块缺失返回空串，不影响预设商品） */
  function customHTML(isTopup) {
    if (!window.UserShopCustom) return '';
    return window.UserShopCustom.section(isTopup);
  }

  /**
   * 自定义额度包（只在四个额度包 TAB 出现，2026-12-08）
   *
   * 放在预设商品卡**下方**：用户先看到「10 元给多少」这类锚点，
   * 再决定要不要自己填数。放在上方会让没有价格概念的人无从下手。
   *
   * 档位由当前 TAB 决定，不由用户再选一次——他已经在那个 TAB 里了，
   * 再让他选一遍等于问「你确定你点的是中级吗」。
   */
  function customQuotaHTML(curTab) {
    if (!window.UserShopCustomQuota || curTab === 'topup') return '';
    const t = S.TABS.find(x => x.key === curTab);
    if (!t || !t.mask) return '';
    return window.UserShopCustomQuota.section(t.mask);
  }

  // isBalanced 用 Q.isBalanced（user-shop-quota.js 导出）：判据只在一处定义，
  // 卡片标签、同价排序、变量表三处必须同源（见那边的注释）。

  /**
   * 变量表（只在额度包档位出现；模块缺失或基准未就绪时返回空串）
   *
   * @param {string} curTab 当前 TAB
   * @param {Array}  items  该 TAB 的商品（已按价格升序）
   */
  function varsHTML(curTab, items) {
    if (curTab === 'topup' || !window.ShopPlanVars) return '';
    const t = S.TABS.find(x => x.key === curTab);
    if (!t || !t.mask) return '';
    return window.ShopPlanVars.section(items, t.mask);
  }

  /**
   * 对照图（只在额度包档位出现；模块缺失或基准未就绪时返回空串）
   *
   * @param {string} curTab 当前 TAB
   * @param {Array}  items  该 TAB 的商品（已按价格升序）
   */
  function chartHTML(curTab, items) {
    if (curTab === 'topup' || !window.ShopPlanChart) return '';
    return window.ShopPlanChart.section(items);
  }

  /**
   * 当前 TAB 的面板：提示语 + 自定义充值 + 卡片网格
   *
   * @param {string} curTab 当前 TAB 的 key
   * @param {object} groups 已按 TAB 分组的商品（S.groupByTab 的返回值）
   */
  function panelHTML(curTab, groups) {
    const t = S.TABS.find(x => x.key === curTab) || S.TABS[0];
    // 同档内按价格升序：用户决策路径是「我预算多少」，
    // 按价格排比按 id 排更贴近真实选择顺序。
    // 排序：先按价格，同价再按版本（全峰版在前、均衡版在后）。
    //
    // 2026-12-08 货架上同一价位有两个包（全峰版 / 均衡版），只按价格排序时
    // 两者的先后取决于数据库返回顺序——刷新一次可能换个顺序，用户会以为
    // 商品在变。同价固定「量少的（全峰版）在前」既稳定，也符合直觉：
    // 先看到标准版，再看到加量版。
    const items = (groups[t.key] || []).slice()
      .sort((a, b) => {
        const d = (+a.price_fen || 0) - (+b.price_fen || 0);
        if (d !== 0) return d;
        const av = (Q && Q.isBalanced(a)) ? 1 : 0;
        const bv = (Q && Q.isBalanced(b)) ? 1 : 0;
        return av - bv;
      });
    const body = items.length
      ? '<div class="shop-grid">' + items.map(S.cardHTML).join('') + '</div>'
      : '<div class="shop-empty">这一档暂时没有在售商品</div>';
    // 说明与对照只挂额度包档位：充值不产生额度包，包内折算对充值用户是噪音
    const note = (curTab !== 'topup' && items.length && window.ShopPlanNote)
      ? window.ShopPlanNote.cardHTML(items)
      : '';
    // 重看入口：弹窗只弹一次，用户想再确认计价规则时点这里
    const relook = (curTab !== 'topup' && window.PricingNotice)
      ? '<p class="shop-relook"><a href="#" id="shop-relook-pricing">'
        + '额度包是怎么算的？</a></p>'
      : '';
    // 退款规则常驻入口：确认弹窗按版本只强制一次，但规则必须**随时可查**——
    // 只在购买时弹一次就等于「买完就查不到」，与「显著提示」的要求相悖。
    // 余额档不挂：余额退款不按额度折算，一句话即可说清（见 TABS.hint）。
    const refundLink = (curTab !== 'topup' && window.ShopNotice)
      ? '<p class="shop-refund-link"><a href="#" id="shop-refund-rules">'
        + '退款与违规处理规则</a></p>'
      : '';
    return '<div class="shop-panel" role="tabpanel">'
      + (t.hint ? '<p class="shop-hint">' + S.esc(t.hint) + '</p>' : '')
      + customHTML(curTab === 'topup')
      + relook
      + refundLink
      + body
      // 自定义额度包（2026-12-08 位置调整，需求原话：「把自定义额度包移动到
      // 具体额度包下方而不是对比表下方」）。
      //
      // 原来它排在对照图与说明卡之后，也就是整页最底部——用户要先读完
      // 三大块说明才看得到「自己填金额」。现在紧跟商品卡网格：先看到这一档
      // 有哪些包、各给多少量，紧接着就是「不满意就自己填」的入口。
      // 变量表/对照图/说明卡仍然在后面，它们是解释，不是购买动作。
      + customQuotaHTML(curTab)
      // 变量表（2026-12-08）：需求方要求「把每个数据是多少、为什么是这个
      // 数据放到购买页，并告知变量是谁，让别人不懂的可以直接复制问 AI」。
      // 位置在自定义额度包**之后**、对照图与说明卡之前：买不买已经定了，
      // 接下来才是「这两个数各自是哪个变量算出来的」。
      + varsHTML(curTab, items)
      // 对照图（2026-12-08）：需求方要求「出个对照图」——同样的钱买包
      // 能跑多少 vs 官方全峰价能跑多少。放在变量表之后：先看懂单价
      // 怎么来的，再看这个单价换来多少量。
      + chartHTML(curTab, items)
      + note
      + '</div>';
  }

  return {
    balanceHTML: balanceHTML,
    customHTML: customHTML,
    customQuotaHTML: customQuotaHTML,
    varsHTML: varsHTML,
    chartHTML: chartHTML,
    panelHTML: panelHTML
  };
})();
