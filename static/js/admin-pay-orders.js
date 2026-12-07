/* ============================================================
   管理端 · 订单管理主控（admin-pay-orders.js）

   只做三件事：拉数据 → 渲染 → 绑筛选与翻页。
   HTML 生成在 admin-pay-orders-render.js（纯函数，无副作用）。

   依赖：api.js、common.js、admin-pay-orders-render.js
   ============================================================ */
'use strict';

(function () {
  const view = document.getElementById('app-view');
  if (!view) return;

  const R = window.AdminPayOrders;
  if (!R) return;

  // 筛选状态放内存：订单查询是「我临时看一下」，不需要分享 URL，
  // 也不必让后退键把它跳乱（与购买页 TAB 同一判断）。
  const filter = { status: '', deliver: '', days: '', q: '', page: 1 };

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    const qs = new URLSearchParams();
    if (filter.status) qs.set('status', filter.status);
    if (filter.deliver) qs.set('deliver', filter.deliver);
    if (filter.days) qs.set('days', filter.days);
    if (filter.q) qs.set('q', filter.q);
    qs.set('page', filter.page);

    let d;
    try {
      d = await Api.call('/api/admin.php?route=pay_orders&' + qs.toString(), {}, true);
    } catch (e) {
      view.innerHTML = '<p class="empty">加载失败：' + R.T((e && e.message) || '未知错误') + '</p>';
      return;
    }
    render(d || {});
  }

  function render(d) {
    const items = d.items || [];
    const sum = d.sum || {};
    view.innerHTML = '<div class="view-head"><h2>订单管理</h2>'
      + '<p class="hint" style="margin:4px 0 0;">在线支付订单。只读列表——'
      + '刷新本页不会触发查单，也不会改动任何订单状态。</p></div>'
      + R.sumHTML(sum)
      + R.filterHTML(filter)
      + R.tableHTML(items)
      + R.pagerHTML(+d.page || 1, +d.pages || 1, +d.total || 0)
      // 退款审核区（2026-12-07）：独立容器 + 独立主控（admin-refunds.js），
      // 这样它自己的筛选/翻页刷新时不会把订单表重建一遍。
      + '<div id="refund-host"><div class="loading">退款申请加载中…</div></div>';
    bind();
    if (window.AdminRefunds) window.AdminRefunds.mount(document.getElementById('refund-host'));
  }

  function bind() {
    const st = document.getElementById('po-status');
    const dv = document.getElementById('po-deliver');
    const dy = document.getElementById('po-days');
    const q = document.getElementById('po-q');
    const btn = document.getElementById('po-search');

    const apply = () => {
      filter.status = st ? st.value : '';
      filter.deliver = dv ? dv.value : '';
      filter.days = dy ? dy.value : '';
      filter.q = q ? q.value.trim() : '';
      filter.page = 1; // 换筛选条件必须回到第一页，否则可能落在空页
      load();
    };
    if (btn) btn.addEventListener('click', apply);
    // 下拉改了就查（选完还要再点一次「查询」很别扭）；
    // 输入框留按钮，避免每敲一个字打一次数据库。
    [st, dv, dy].forEach(el => { if (el) el.addEventListener('change', apply); });
    if (q) q.addEventListener('keydown', ev => { if (ev.key === 'Enter') { ev.preventDefault(); apply(); } });

    view.querySelectorAll('[data-page]').forEach(b => {
      b.addEventListener('click', () => {
        if (b.disabled) return;
        filter.page = +b.dataset.page || 1;
        load();
      });
    });
  }

  load();
})();
