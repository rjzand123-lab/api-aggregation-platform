/* ============================================================
   用户端 · 支付方式弹窗里的退款说明（user-pay-refund-note.js）

   ## 为什么需要它（2026-12-07 补）

   购买额度包前的 3 秒确认弹窗按 VERSION **只弹一次**
   （见 user-shop-notice.js 文件头）。于是老用户第二次购买时，从点「购买」
   到收银台之间**再没有任何条款提示**——而这一屏恰恰是掏钱的那一屏。
   确认弹窗的设计前提是「规则随时可查」，但前提要真的落地：这里就是落地位置。

   ## 为什么从 user-pay-method.js 拆出来

   那份文件加完这段到了 249 行，超 240 死线。拆的依据是职责：
   user-pay-method.js 回答「怎么选支付方式」，本文件回答
   「掏钱前那一条退款提示长什么样、点了看全文去哪」。

   ## 为什么是一行而不是整块 summaryHTML

   弹窗宽度 420px，两个选项卡 + 按钮已占满一屏。塞进完整摘要会把
   「去支付」挤出视口，用户为了付款必须滚动——那比不提示更糟。
   所以只留三档结论 + 人工审核，完整规则走链接。

   ## 文案从哪来

   RefundRules.shortHTML()（user-refund-rules.js，对外文本唯一来源）。
   本文件只负责「放在哪、点了之后怎么降级」，不写任何条款正文。

   依赖：user-refund-rules.js（RefundRules）、user-shop-notice.js（openFull）
   ============================================================ */
'use strict';

window.PayRefundNote = (() => {
  /**
   * 说明块 HTML（模块缺失时返回空串，调用方据此不渲染）
   *
   * 完整规则入口只在 ShopNotice.openFull 真的存在时给出：没有它还渲染一个
   * 链接，等于给了一个点了没反应的东西，比不给更差。
   */
  function html() {
    const R = window.RefundRules;
    if (!R || typeof R.shortHTML !== 'function') return '';
    const canOpenFull = window.ShopNotice && typeof window.ShopNotice.openFull === 'function';
    return '<div class="pm-refund">'
      + R.shortHTML()
      + (canOpenFull
        ? '<a href="#" class="pm-refund-more" id="pm-refund-more">查看完整规则</a>'
        : '')
      + '</div>';
  }

  /**
   * 绑定「查看完整规则」
   *
   * 在弹窗内再叠一层只读弹窗（ShopNotice.openFull），**外层不关闭**：
   * 用户看完规则回来还能直接点「去支付」；否则关掉再重选一次支付方式，
   * 等于把「查规则」变成一次惩罚。
   *
   * @param {HTMLElement} root 支付方式弹窗根节点（不存在时静默返回）
   */
  function bind(root) {
    if (!root) return;
    const more = root.querySelector('#pm-refund-more');
    if (!more) return;
    more.addEventListener('click', ev => {
      ev.preventDefault();
      if (window.ShopNotice && typeof window.ShopNotice.openFull === 'function') {
        window.ShopNotice.openFull();
      }
    });
  }

  return { html, bind };
})();
