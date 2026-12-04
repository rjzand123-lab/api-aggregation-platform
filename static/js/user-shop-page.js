/* ============================================================
   用户端 · 购买商品页主控（user-shop-page.js）

   只做三件事：拉数据 → 渲染 → 绑定购买点击。
   卡片 HTML 与格式化在 user-shop.js（纯函数），
   支付弹窗在 user-wallet-shop-pay.js（复用，不重写）。
   ============================================================ */
(function () {
  'use strict';

  const S = window.UserShop;
  const view = document.getElementById('shop-view');
  if (!view || !S) return;

  function apiErr(e) {
    if (window.App && App.flash) App.flash((e && e.message) || '操作失败', true);
  }

  /** 余额条：买之前先让用户知道自己有多少钱，避免点了才发现不够 */
  function balanceHTML(bal) {
    return '<div class="shop-balance">'
      + '<span>当前余额 <b>¥' + S.money(bal) + '</b></span>'
      + '<a href="wallet.html">去钱包充值 →</a>'
      + '</div>';
  }

  /**
   * 渲染
   *
   * 事件用**委托绑在容器上，且只绑一次**（模块级 flag）。
   * 曾经写成每次 render 都 addEventListener，刷新三次后点一下购买会弹三个窗口——
   * 因为旧的监听器没有随 innerHTML 消失（容器本身没被替换）。
   */
  function render(items, bal) {
    const packs = [], topups = [];
    items.forEach(function (p) {
      (S.groupOf(p) === 'topup' ? topups : packs).push(p);
    });
    // 分组内按价格升序：用户决策路径是「我预算多少」，
    // 按价格排比按 id 排更贴近真实选择顺序。
    const byPrice = function (a, b) { return (+a.price_fen || 0) - (+b.price_fen || 0); };
    packs.sort(byPrice);
    topups.sort(byPrice);

    S.markFeatured(items);

    const body = S.groupHTML('额度包', '按量购买，用完再买', packs)
      + S.groupHTML('余额充值', '按实际调用量扣费', topups);

    view.innerHTML = (bal === null ? '' : balanceHTML(bal))
      + (body || '<div class="shop-empty">暂无在售商品</div>');
  }

  /**
   * 点购买 → 下单 → 弹支付
   *
   * 流程与原钱包页一致（user-wallet-shop.js 的 buy）：
   *   POST pay_create {product_id} → 拿订单 → WalletShopPay.show(d, p, onPaid)
   *
   * 不直接复用 WalletShop.buy：它把「找到商品行 + 禁用按钮 + 恢复按钮」
   * 都耦合在钱包页的 DOM 结构里。这里商品行就在事件目标上，
   * 自己处理更简单，也避免为一个按钮引入整块依赖。
   */
  async function onClick(ev) {
    const btn = ev.target.closest('[data-buy]');
    if (!btn || btn.disabled) return;
    const id = +btn.dataset.buy;
    if (!id) return;
    if (!window.WalletShopPay || typeof window.WalletShopPay.show !== 'function') {
      apiErr(new Error('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试'));
      return;
    }
    // 下单期间禁用按钮：重复点击会建出多张订单（库存被占用两次，
    // 且用户可能付两笔）。恢复放在 finally，失败也要能再点。
    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '下单中…';
    try {
      const d = await Api.call('/api/user.php?route=pay_create', {
        method: 'POST', body: { product_id: id }, csrf: true,
      });
      const p = { id: id, name: btn.dataset.name || '' };
      window.WalletShopPay.show(d, p, load);
    } catch (e) {
      apiErr(e);
      // 库存不足/商品下架时顺手刷新，让界面与真实库存对齐
      load();
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
  }
  view.addEventListener('click', onClick);

  async function load() {
    view.innerHTML = '<div class="shop-empty">加载中…</div>';
    let list;
    try {
      const d = await Api.call('/api/user.php?route=products_public');
      list = (d && d.items) || [];
    } catch (e) {
      view.innerHTML = '<div class="shop-empty">商品加载失败：'
        + S.esc((e && e.message) || '未知错误') + '</div>';
      return;
    }
    // 余额单独拉且**失败不影响商品展示**：能不能买到是主信息，
    // 余额只是辅助。整页因为余额接口失败而空白是最差的降级。
    let wallet = null;
    try {
      const w = await Api.call('/api/user.php?route=wallet');
      wallet = w && typeof w.balance !== 'undefined' ? w.balance : null;
    } catch (e) { wallet = null; }

    render(list, wallet);
  }

  load();
})();
