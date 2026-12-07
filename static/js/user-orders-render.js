/* ============================================================
   用户端 · 我的订单（user-orders-render.js）

   纯格式化模块：给定数据产出 HTML，无状态、不发请求。
   主控在 user-orders.js。

   ## 为什么不显示支付链接
   
   旧单的 pay_page 指向平台侧那张单，**已关闭的单在平台也关了**，
   点进去是付不了的页面。所以待支付单显示「继续支付」按钮，
   点了走 pay_repay 新建一笔（后端会关旧单、还库存、按原商品重建）。

   依赖：window.WalletCtx（T / money）
   ============================================================ */
'use strict';

window.UserOrdersRender = (() => {
  const { T, money } = window.WalletCtx;

  // 状态 → 文案与配色类。文案在 userorders.go 里也有一份（后端下发
  // status_text），这里只作为缺失时的兜底——两处都写是刻意的：
  // 后端那份保证 API 自洽，这份保证前端不依赖后端措辞也能渲染。
  const STATUS = {
    CREATED:  { text: '待支付', cls: 'warn' },
    PAYING:   { text: '支付中', cls: 'warn' },
    PAID:     { text: '已支付', cls: 'ok' },
    CLOSED:   { text: '已关闭', cls: 'muted' },
    REFUNDED: { text: '已退款', cls: 'muted' },
    FAILED:   { text: '下单失败', cls: 'err' },
  };

  function statusTag(st, text) {
    const m = STATUS[st] || { cls: 'muted' };
    const label = text || m.text || st;
    return '<span class="uo-tag uo-tag-' + m.cls + '">' + T(label) + '</span>';
  }

  /**
   * 一张订单卡
   *
   * 用卡片而不是表格行：手机上表格会横向溢出（订单有 5 个字段），
   * 而卡片天然纵向堆叠。桌面端卡片也是全宽单列，与钱包流水一致。
   */
  function cardHTML(o) {
    // 实付金额优先：平台可能附加通道费，展示订单金额会让用户
    // 在收银台看到不一样的数字
    const payFen = +(o.pay_amount || o.amount || 0);
    const canRepay = !!o.can_repay;
    // 退款状态（2026-12-07）：后端在订单列表里顺带下发（见 userrefund.go 的
    // attachRefundState），前端不做任何金额判断——能不能退由后端 can_refund 决定。
    const refundTag = o.refund_status
      ? '<span class="uo-meta">退款' + T(o.refund_status_text || '') +
        (o.refund_status === 'REJECTED' && o.refund_remark ? '：' + T(o.refund_remark) : '') +
        '</span>'
      : '';
    const refundBtn = o.can_refund
      ? '<button type="button" class="btn ghost uo-refund" data-refund="' +
        T(o.out_trade_no) + '">申请退款</button>'
      : '';
    return '<div class="uo-card">'
      + '<div class="uo-card-head">'
      + '<span class="uo-subject">' + T(o.subject || '订单') + '</span>'
      + statusTag(o.status, o.status_text)
      + '</div>'
      + '<div class="uo-card-body">'
      + '<span class="uo-amount">¥' + money(payFen / 100, 2) + '</span>'
      + '<span class="uo-meta">' + T(o.created_at) + '</span>'
      + '</div>'
      + '<div class="uo-card-foot">'
      + '<span class="uo-no">订单号 ' + T(o.out_trade_no) + '</span>'
      + (canRepay
        ? '<span class="uo-actions">'
          + '<button type="button" class="btn ghost uo-cancel" data-cancel="'
          + T(o.out_trade_no) + '">取消订单</button>'
          + '<button type="button" class="btn primary uo-repay" data-repay="'
          + T(o.out_trade_no) + '">继续支付</button>'
          + '</span>'
        : '<span class="uo-actions">'
          + (o.paid_at ? '<span class="uo-meta">支付于 ' + T(o.paid_at) + '</span>' : '')
          + refundTag + refundBtn + '</span>')
      + '</div>'
      + '</div>';
  }

  /** 筛选栏（状态） */
  function filterHTML(cur) {
    const opt = (v, label) =>
      '<option value="' + v + '"' + (cur === v ? ' selected' : '') + '>' + T(label) + '</option>';
    return '<div class="uo-filter">'
      + '<select id="uo-status">'
      + opt('', '全部')
      + opt('CREATED', '待支付')
      + opt('PAID', '已支付')
      + opt('CLOSED', '已关闭')
      + opt('REFUNDED', '已退款')
      + '</select>'
      + '</div>';
  }

  /** 列表主体 */
  function listHTML(items) {
    if (!items || !items.length) {
      return '<p class="empty">还没有订单。'
        + '<a href="shop.html">去购买商品 →</a></p>';
    }
    return '<div class="uo-list">' + items.map(cardHTML).join('') + '</div>';
  }

  /** 翻页 */
  function pagerHTML(page, pages, total) {
    if (pages <= 1) {
      return '<div class="uo-pager"><span class="muted">共 ' + (+total || 0) + ' 笔</span></div>';
    }
    return '<div class="uo-pager">'
      + '<button type="button" class="btn ghost" data-page="' + (page - 1) + '"'
      + (page <= 1 ? ' disabled' : '') + '>上一页</button>'
      + '<span class="muted">第 ' + page + ' / ' + pages + ' 页</span>'
      + '<button type="button" class="btn ghost" data-page="' + (page + 1) + '"'
      + (page >= pages ? ' disabled' : '') + '>下一页</button>'
      + '</div>';
  }

  return { filterHTML, listHTML, pagerHTML, statusTag };
})();
