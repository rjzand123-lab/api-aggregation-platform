/* ============================================================
   管理端 · 退款审核（admin-refunds-render.js）

   纯格式化模块：给定数据产出 HTML，无状态、不发请求。
   主控在 admin-refunds.js。挂在「订单管理」页下半部分，不新开页面。

   复用订单页的 po-* 样式类（admin-pay-orders.css），不新增 CSS：
   退款单与订单是同一张表的两侧，配色/密度不一致反而更难扫。
   ============================================================ */
'use strict';

window.AdminRefundsRender = (() => {
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));
  const money = fen => ((+fen || 0) / 100).toFixed(2);
  const pct = ppm => ((+ppm || 0) / 10000).toFixed(2) + '%';

  const STATUS = {
    PENDING:  { text: '待审核', cls: 'warn' },
    APPROVED: { text: '已通过', cls: 'ok' },
    REJECTED: { text: '已拒绝', cls: 'muted' },
  };

  function statusTag(st, text) {
    const m = STATUS[st] || { text: st || '未知', cls: '' };
    return '<span class="po-tag po-tag-' + m.cls + '">' + T(text || m.text) + '</span>';
  }

  /** 顶部汇总：待审笔数/金额 + 已通过金额 */
  function sumHTML(s) {
    return '<div class="po-sum">'
      + '<div class="po-sum-item"><span class="po-sum-label">待审核</span>'
      + '<b class="po-sum-num">' + (+s.pending_count || 0) + '</b>'
      + '<span class="po-sum-sub">笔 · 申请 ¥' + money(s.pending_fen) + '</span></div>'
      + '<div class="po-sum-item"><span class="po-sum-label">已通过退款</span>'
      + '<b class="po-sum-num">¥' + money(s.approved_fen) + '</b>'
      + '<span class="po-sum-sub">' + (+s.approved_count || 0) + ' 笔</span></div>'
      + '</div>';
  }

  /** 筛选栏 */
  function filterHTML(f) {
    const opt = (v, label) =>
      '<option value="' + v + '"' + (f.status === v ? ' selected' : '') + '>' + T(label) + '</option>';
    return '<div class="po-filter">'
      + '<select id="rf-status">'
      + opt('', '全部状态')
      + opt('PENDING', '待审核')
      + opt('APPROVED', '已通过')
      + opt('REJECTED', '已拒绝')
      + '</select>'
      + '<input id="rf-q" type="search" placeholder="订单号（前缀）" value="' + T(f.q) + '">'
      + '<button type="button" class="btn primary" id="rf-search">查询</button>'
      + '</div>';
  }

  /** 审核操作格：金额 + 备注 + 两个按钮（仅待审核行） */
  function actionCells(o) {
    if (o.status !== 'PENDING') {
      return '<td colspan="2" class="po-mono">'
        + T(o.auditor ? o.auditor + ' · ' : '') + T(o.reviewed_at || '')
        + '</td><td>' + T(o.audit_remark) + '</td>';
    }
    // 金额默认填「建议金额」：违规封禁的单后端已扣掉违约金（suggest_fen），
    // 普通单的 suggest_fen 就等于 refundable_fen，所以这里统一取 suggest_fen。
    //
    // 为什么不直接改成「自动少退」：钱的事必须由人拍板。后端只给建议值，
    // 审核人看到默认值 + 一行说明，觉得不对就改大或改小——与
    // refund_review.go「代码不替人决定金额」的原则一致。
    const amt = (o.suggest_fen === undefined || o.suggest_fen === null)
      ? o.refundable_fen : o.suggest_fen;
    const note = o.violation_ban
      ? '<div class="po-tag po-tag-warn" title="用户当前被封禁，按违规封禁口径折算">'
        + '违规封禁 · 扣 ' + (+o.violation_pct || 0) + '%（¥' + money(o.violation_fen) + '）</div>'
      : '';
    return '<td colspan="2">' + note + '<input class="rf-amount" type="number" step="0.01" min="0"'
      + ' data-id="' + T(o.id) + '" value="' + money(amt) + '" style="width:96px">'
      + ' <input class="rf-remark" type="text" placeholder="备注/拒绝原因" data-id="' + T(o.id) + '"'
      + ' style="width:190px"></td>'
      + '<td>'
      + '<button type="button" class="btn primary" data-approve="' + T(o.id) + '">通过</button> '
      + '<button type="button" class="btn ghost" data-reject="' + T(o.id) + '">拒绝</button>'
      + '</td>';
  }

  /** 单行 */
  function rowHTML(o) {
    const batch = o.batch_id
      ? ('剩余 ' + (+o.batch_remain || 0) + ' / ' + (+o.batch_limit || 0)
         + (o.batch_expire ? '，' + T(o.batch_expire) + ' 到期' : ''))
      : '未关联';
    const warn = o.need_manual
      ? '<div class="po-tag po-tag-warn">需人工核定</div>'
      : '';
    return '<tr>'
      + '<td class="po-mono">' + T(o.created_at) + '</td>'
      + '<td class="po-mono">' + T(o.out_trade_no) + '</td>'
      + '<td>' + T(o.username || ('#' + o.user_id)) + '</td>'
      + '<td class="po-num">¥' + money(o.paid_fen) + '</td>'
      + '<td class="po-num">' + pct(o.used_ppm) + '</td>'
      + '<td class="po-num">¥' + money(o.consumed_fen) + '</td>'
      + '<td class="po-num"><b>¥' + money(o.refundable_fen) + '</b></td>'
      + '<td>' + T(batch) + warn + '</td>'
      + '<td>' + statusTag(o.status, o.status_text) + '</td>'
      + actionCells(o)
      + '</tr>';
  }

  function tableHTML(items) {
    if (!items || !items.length) return '<p class="empty">没有符合条件的退款申请</p>';
    return '<div class="po-table-wrap"><table class="po-table">'
      + '<thead><tr>'
      + '<th>申请时间</th><th>订单号</th><th>用户</th><th class="po-num">实付</th>'
      + '<th class="po-num">已用</th><th class="po-num">已消耗</th><th class="po-num">可退</th>'
      + '<th>额度批次</th><th>状态</th><th colspan="2">审核</th><th>备注</th>'
      + '</tr></thead><tbody>'
      + items.map(rowHTML).join('')
      + '</tbody></table></div>';
  }

  function pagerHTML(page, pages, total) {
    if (pages <= 1) {
      return '<div class="po-pager"><span class="muted">共 ' + (+total || 0) + ' 条</span></div>';
    }
    return '<div class="po-pager">'
      + '<button type="button" class="btn ghost" data-rf-page="' + (page - 1) + '"'
      + (page <= 1 ? ' disabled' : '') + '>上一页</button>'
      + '<span class="muted">第 ' + page + ' / ' + pages + ' 页 · 共 ' + (+total || 0) + ' 条</span>'
      + '<button type="button" class="btn ghost" data-rf-page="' + (page + 1) + '"'
      + (page >= pages ? ' disabled' : '') + '>下一页</button>'
      + '</div>';
  }

  /** 整块面板（含标题与「不自动退款」的说明） */
  function panelHTML(d, f) {
    const items = (d && d.items) || [];
    const page = +((d && d.page) || 1);
    const pages = +((d && d.pages) || 1);
    const total = +((d && d.total) || 0);
    return '<div class="view-head" style="margin-top:26px;"><h2>退款审核</h2>'
      + '<p class="hint" style="margin:4px 0 0;">用户提交的退款申请。通过 = 订单转「已退款」'
      + ' + 该额度批次剩余额度作废 + 写资金审计。</p>'
      + '<p class="hint" style="margin:2px 0 0;"><b>本系统不会自动向支付渠道退钱</b>——'
      + '请拿订单号到渠道后台手动退款，并把凭证/时间写进备注。</p></div>'
      + sumHTML((d && d.sum) || {})
      + filterHTML(f)
      + tableHTML(items)
      + pagerHTML(page, pages, total);
  }

  return { panelHTML, sumHTML, filterHTML, tableHTML, pagerHTML, statusTag, money, T };
})();
