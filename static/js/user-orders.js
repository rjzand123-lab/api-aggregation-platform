/* ============================================================
   用户端 · 我的订单主控（user-orders.js）

   拉数据 → 渲染 → 绑筛选/翻页/续付。
   HTML 生成在 user-orders-render.js（纯函数）。
   支付弹窗复用 user-wallet-shop-pay.js（与购买页同一份）。

   依赖：api.js、common.js、user-wallet-ctx.js、
        user-orders-render.js、user-wallet-shop-pay.js
   ============================================================ */
'use strict';

(function () {
  const view = document.getElementById('orders-view');
  const R = window.UserOrdersRender;
  if (!view || !R) return;

  const filter = { status: '', page: 1 };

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
      b.addEventListener('click', () => repay(b));
    });
  }

  /**
   * 续付：让后端新建一笔订单，然后复用购买页的支付弹窗
   *
   * ## 为什么不是「打开旧支付链接」
   *
   * 旧单的 expire_at 已过、平台侧那张单也可能已关闭，打开是一张付不了的
   * 页面。后端 pay_repay 会关旧单、归还库存、按原商品重新建单，
   * 用户看到的是同一件商品同样的价格，只是订单号变了。
   *
   * ## 为什么要带 app_type
   *
   * 平台用它决定用「电脑网站支付」还是「手机网站支付」，选错不报错、
   * 只表现为收银台打不开。这里按当前设备传，与购买页同口径。
   */
  async function repay(btn) {
    if (btn.disabled) return;
    const no = btn.dataset.repay;
    const old = btn.textContent;
    btn.disabled = true;
    btn.textContent = '下单中…';
    try {
      const appType = window.PayOptions ? window.PayOptions.guessDevice() : '';
      const d = await Api.call('/api/user.php?route=pay_repay', {
        method: 'POST',
        body: { out_trade_no: no, app_type: appType },
        csrf: true,
      });
      if (!window.WalletShopPay || typeof window.WalletShopPay.show !== 'function') {
        App.flash('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试', true);
        return;
      }
      // 到账后刷新列表：订单状态要从「待支付」变成「已支付」，
      // 而新订单号也会出现在列表里
      window.WalletShopPay.show(d, { name: d.subject || '' }, load);
    } catch (e) {
      App.flash((e && e.message) || '续付失败', true);
    } finally {
      btn.disabled = false;
      btn.textContent = old;
    }
  }

  load();
})();
