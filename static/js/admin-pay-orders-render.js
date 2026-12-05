/* ============================================================
   管理端 · 订单管理（admin-pay-orders.js）

   数据来源：GET /api/admin.php?route=pay_orders（只读，不写库、不打平台）

   为什么单独一页而不是塞进「用户与资金」：订单是**支付单据**，与余额流水
   是两回事——流水记「钱变了多少」，订单记「用户付了哪一笔、平台单号是什么、
   货发没发出去」。混在一页会让对账时找不到平台单号。

   字段约定与用户端 pay_status 一致（out_trade_no / order_no / amount /
   status），不另起一套名字。
   ============================================================ */
'use strict';

window.AdminPayOrders = (() => {
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));
  const money = (fen, d = 2) => ((+fen || 0) / 100).toFixed(d);

  // 状态 → 中文与配色类（配色只用主题变量，不写死颜色）
  const STATUS = {
    CREATED:  { text: '待支付', cls: 'muted' },
    PAYING:   { text: '支付中', cls: 'muted' },
    PAID:     { text: '已支付', cls: 'ok' },
    CLOSED:   { text: '已关闭', cls: 'muted' },
    REFUNDED: { text: '已退款', cls: 'warn' },
    FAILED:   { text: '失败',   cls: 'err' },
  };

  function statusTag(st) {
    const m = STATUS[st] || { text: st || '未知', cls: '' };
    return '<span class="po-tag po-tag-' + m.cls + '">' + T(m.text) + '</span>';
  }

  /** 发货状态：失败与部分发货必须显眼——那是需要人处理的 */
  function deliverTag(text, state) {
    const cls = state === 'FAILED' ? 'err' : state === 'PARTIAL' ? 'warn'
      : state === 'DELIVERED' ? 'ok' : 'muted';
    return '<span class="po-tag po-tag-' + cls + '">' + T(text) + '</span>';
  }

  /** 筛选栏：状态 / 发货 / 天数 / 关键词 */
  function filterHTML(f) {
    const opt = (v, label, cur) =>
      '<option value="' + v + '"' + (cur === v ? ' selected' : '') + '>' + T(label) + '</option>';
    return '<div class="po-filter">'
      + '<select id="po-status">'
      + opt('', '全部状态', f.status)
      + Object.keys(STATUS).map(k => opt(k, STATUS[k].text, f.status)).join('')
      + '</select>'
      + '<select id="po-deliver">'
      + opt('', '全部发货状态', f.deliver)
      + opt('DONE', '已发货', f.deliver)
      + opt('FAILED', '发货失败', f.deliver)
      + opt('PARTIAL', '部分发货', f.deliver)
      + opt('NONE', '未发货', f.deliver)
      + '</select>'
      + '<select id="po-days">'
      + opt('', '全部时间', f.days)
      + opt('1', '最近 1 天', f.days)
      + opt('7', '最近 7 天', f.days)
      + opt('30', '最近 30 天', f.days)
      + '</select>'
      + '<input id="po-q" type="search" placeholder="单号（我方或平台）" value="' + T(f.q) + '">'
      + '<button type="button" class="btn primary" id="po-search">查询</button>'
      + '</div>';
  }

  /** 汇总条：已入账金额是这一页最该被看见的数字 */
  function sumHTML(s) {
    return '<div class="po-sum">'
      + '<div class="po-sum-item"><span class="po-sum-label">已入账</span>'
      + '<b class="po-sum-num">¥' + money(s.paid_fen) + '</b>'
      + '<span class="po-sum-sub">' + (+s.paid_count || 0) + ' 笔</span></div>'
      + '<div class="po-sum-item"><span class="po-sum-label">已退款</span>'
      + '<b class="po-sum-num">¥' + money(s.refunded_fen) + '</b></div>'
      + '<div class="po-sum-item"><span class="po-sum-label">待支付</span>'
      + '<b class="po-sum-num">' + (+s.pending_count || 0) + '</b><span class="po-sum-sub">笔</span></div>'
      + '</div>';
  }

  /** 单行 */
  function rowHTML(o) {
    // 平台单号可点：跳平台支付页（只对未支付的单有意义，已付的也能看状态）
    const plat = o.order_no
      ? '<a href="https://pay.yiqion.cn/pay/' + encodeURIComponent(o.order_no)
        + '" target="_blank" rel="noopener noreferrer">' + T(o.order_no) + '</a>'
      : '—';
    return '<tr>'
      + '<td class="po-mono">' + T(o.created_at) + '</td>'
      + '<td class="po-mono">' + T(o.out_trade_no) + '</td>'
      + '<td class="po-mono">' + plat + '</td>'
      + '<td>' + T(o.username || ('#' + o.user_id)) + '</td>'
      + '<td>' + T(o.subject) + '</td>'
      + '<td class="po-num">¥' + money(o.amount) + '</td>'
      + '<td>' + statusTag(o.status) + '</td>'
      + '<td>' + deliverTag(o.deliver_text, o.deliver) + '</td>'
      + '<td class="po-mono">' + (o.paid_at ? T(o.paid_at) : '—') + '</td>'
      + '</tr>';
  }

  function tableHTML(items) {
    if (!items.length) return '<p class="empty">没有符合条件的订单</p>';
    return '<div class="po-table-wrap"><table class="po-table">'
      + '<thead><tr>'
      + '<th>创建时间</th><th>我方单号</th><th>平台单号</th><th>用户</th>'
      + '<th>标题</th><th class="po-num">金额</th><th>状态</th><th>发货</th><th>支付时间</th>'
      + '</tr></thead><tbody>'
      + items.map(rowHTML).join('')
      + '</tbody></table></div>';
  }

  function pagerHTML(page, pages, total) {
    if (pages <= 1) {
      return '<div class="po-pager"><span class="muted">共 ' + total + ' 条</span></div>';
    }
    return '<div class="po-pager">'
      + '<button type="button" class="btn ghost" data-page="' + (page - 1) + '"'
      + (page <= 1 ? ' disabled' : '') + '>上一页</button>'
      + '<span class="muted">第 ' + page + ' / ' + pages + ' 页 · 共 ' + total + ' 条</span>'
      + '<button type="button" class="btn ghost" data-page="' + (page + 1) + '"'
      + (page >= pages ? ' disabled' : '') + '>下一页</button>'
      + '</div>';
  }

  return { filterHTML, sumHTML, tableHTML, pagerHTML, money, T };
})();
