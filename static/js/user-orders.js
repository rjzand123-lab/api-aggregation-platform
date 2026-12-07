/* ============================================================
   用户端 · 我的订单主控（user-orders.js）

   拉数据 → 渲染 → 绑筛选/翻页。
   HTML 生成在 user-orders-render.js（纯函数）。
   行内动作（退款 / 续付 / 取消）在 user-orders-actions.js：那三条流程
   各自带「不可逆动作」的确认文案与错误处理，与列表装配是两件事。
   支付弹窗复用 user-wallet-shop-pay.js（与购买页同一份）。

   依赖：api.js、common.js、user-wallet-ctx.js、
        user-orders-render.js、user-orders-actions.js、user-wallet-shop-pay.js
   ============================================================ */
'use strict';

(function () {
  const view = document.getElementById('orders-view');
  const R = window.UserOrdersRender;
  const A = window.UserOrdersActions;
  if (!view || !R || !A) return;

  const filter = { status: '', page: 1 };

  // 行内动作要能刷新列表（退款/续付/取消后状态变了），而刷新必须带上
  // 当前筛选与页码——所以由本文件把 load 注入进去，动作文件不自己取全局。
  const actions = A.create({ load: load });

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    const qs = new URLSearchParams();
    if (filter.status) qs.set('status', filter.status);
    qs.set('page', filter.page);

    let d;
    try {
      d = await Api.call('/api/user.php?route=user_orders&' + qs.toString(), {}, true);
    } catch (e) {
      view.innerHTML = '<p class="empty">加载失败：'
        + App.esc((e && e.message) || '未知错误') + '</p>';
      return;
    }
    render(d || {});
  }

  function render(d) {
    view.innerHTML = R.filterHTML(filter.status)
      + R.listHTML(d.items)
      + R.pagerHTML(+d.page || 1, +d.pages || 1, +d.total || 0);
    bind(d);
  }

  function bind() {
    const sel = document.getElementById('uo-status');
    if (sel) {
      sel.addEventListener('change', () => {
        filter.status = sel.value;
        filter.page = 1; // 换筛选必须回第一页，否则可能落在空页
        load();
      });
    }

    view.querySelectorAll('[data-page]').forEach(b => {
      b.addEventListener('click', () => {
        if (b.disabled) return;
        filter.page = +b.dataset.page || 1;
        load();
      });
    });

    view.querySelectorAll('[data-repay]').forEach(b => {
      b.addEventListener('click', () => actions.repay(b));
    });

    view.querySelectorAll('[data-cancel]').forEach(b => {
      b.addEventListener('click', () => actions.cancel(b));
    });

    view.querySelectorAll('[data-refund]').forEach(b => {
      b.addEventListener('click', () => actions.applyRefund(b));
    });
  }

  load();
})();
