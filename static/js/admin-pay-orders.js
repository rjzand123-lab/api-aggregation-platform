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

  // 支付配置（2026-12-08 从系统设置搬来）：与订单一起取，失败按「未配置」渲染。
  // 单独取而不是塞进 pay_orders 的返回：两者是不同的后端接口，
  // 合并进一个响应会让「订单接口」多背一个与订单无关的契约。
  let payCfg = { pay_biz_line: '', pay_api_key_set: false, pay_notify_base: '', ready: false };

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    const qs = new URLSearchParams();
    if (filter.status) qs.set('status', filter.status);
    if (filter.deliver) qs.set('deliver', filter.deliver);
    if (filter.days) qs.set('days', filter.days);
    if (filter.q) qs.set('q', filter.q);
    qs.set('page', filter.page);

    // 支付配置与订单并行取：两者互不依赖，串行会让首屏多等一个往返
    const [dRes, payRes] = await Promise.allSettled([
      Api.call('/api/admin.php?route=pay_orders&' + qs.toString(), {}, true),
      Api.call('/api/admin.php?route=pay_settings', {}, true),
    ]);
    if (payRes.status === 'fulfilled' && payRes.value) payCfg = payRes.value;
    if (dRes.status === 'rejected') {
      view.innerHTML = '<p class="empty">加载失败：'
        + R.T((dRes.reason && dRes.reason.message) || '未知错误') + '</p>';
      return;
    }
    render(dRes.value || {});
  }

  /**
   * 渲染整页（三个标签：订单 / 退款 / 支付配置）
   *
   * ## 为什么改成标签（2026-12-08）
   *
   * 需求：「有一些可以合并进同一个里面，有一些可以从系统设置里面拿出来」。
   * 支付配置原本在系统设置页——它和订单是同一条资金链的两面：订单是钱进来了，
   * 支付配置是钱怎么进来的。排查「用户下单报错」时要两边来回切页。
   *
   * ## 为什么三块内容一次性渲染、只切 hidden
   *
   * 各块的模块在 mount 时用 querySelector 绑定元素，若面板在切换时才创建，
   * 那些绑定会落空（点了没反应）。详见 admin-tabs.js 文件头。
   */
  function render(d) {
    const items = d.items || [];
    const sum = d.sum || {};
    const tabs = AdminTabs.build([
      {
        id: 'orders', label: '订单',
        html: '<p class="hint" style="margin:0 0 12px;">在线支付订单。只读列表——'
          + '刷新本页不会触发查单，也不会改动任何订单状态。</p>'
          + R.sumHTML(sum) + R.filterHTML(filter) + R.tableHTML(items)
          + R.pagerHTML(+d.page || 1, +d.pages || 1, +d.total || 0),
      },
      {
        // 退款审核区（2026-12-07）：独立容器 + 独立主控（admin-refunds.js），
        // 这样它自己的筛选/翻页刷新时不会把订单表重建一遍。
        id: 'refunds', label: '退款审核',
        html: '<div id="refund-host"><div class="loading">退款申请加载中…</div></div>',
      },
      {
        // 支付配置（2026-12-08 从系统设置搬来）：读不到时按「未配置」渲染，
        // 不阻塞订单与退款两块——它们是只读的，没理由被一个配置读失败拖住。
        id: 'pay', label: '支付配置',
        html: window.AdminPayConfig ? AdminPayConfig.card(payCfg) : '',
      },
    ]);
    view.innerHTML = '<div class="view-head"><h2>订单管理</h2></div>' + tabs.html;
    tabs.bind();
    bind();
    if (window.AdminRefunds) window.AdminRefunds.mount(document.getElementById('refund-host'));
    if (window.AdminPayConfig) AdminPayConfig.mount(document.getElementById('apanel-pay'));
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
