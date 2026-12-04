/* ============================================================
   用户端 · 购买商品页主控（user-shop-page.js）

   只做三件事：拉数据 → 渲染 TAB 与卡片 → 绑定购买点击。
   卡片 HTML 与格式化在 user-shop.js（纯函数），
   支付弹窗在 user-wallet-shop-pay.js（复用，不重写）。

   ## 为什么 TAB 状态不放在 URL

   商城是「逛一下决定买什么」的页面，用户很少需要分享「我在高级 TAB」。
   放 URL 要处理 pushState/popstate，还要防后退键把 TAB 跳乱；
   收益是零，成本是一堆边界情况。用内存变量即可。
   ============================================================ */
(function () {
  'use strict';

  const S = window.UserShop;
  const view = document.getElementById('shop-view');
  if (!view || !S) return;

  // 当前 TAB 与已拉到的商品（切 TAB 不重新请求）
  let curTab = 'tier1';
  let allItems = [];
  let groups = {};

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

  /** TAB 条：每个标签带该档在售数量，用户一眼看到哪档有货 */
  function tabsHTML() {
    return '<div class="shop-tabs" role="tablist">'
      + S.TABS.map(t => {
        const n = (groups[t.key] || []).length;
        const on = t.key === curTab;
        return '<button type="button" class="shop-tab' + (on ? ' is-on' : '') + '"'
          + ' role="tab" aria-selected="' + on + '" data-tab="' + t.key + '">'
          + '<span class="shop-tab-name">' + S.esc(t.name) + '</span>'
          + (t.badge ? '<span class="shop-tab-badge">' + S.esc(t.badge) + '</span>' : '')
          + (n ? '<span class="shop-tab-n">' + n + '</span>' : '')
          + '</button>';
      }).join('')
      + '</div>';
  }

  /** 当前 TAB 的面板：提示语 + 卡片网格 */
  function panelHTML() {
    const t = S.TABS.find(x => x.key === curTab) || S.TABS[0];
    // 同档内按价格升序：用户决策路径是「我预算多少」，
    // 按价格排比按 id 排更贴近真实选择顺序。
    const items = (groups[t.key] || []).slice()
      .sort((a, b) => (+a.price_fen || 0) - (+b.price_fen || 0));
    const body = items.length
      ? '<div class="shop-grid">' + items.map(S.cardHTML).join('') + '</div>'
      : '<div class="shop-empty">这一档暂时没有在售商品</div>';
    return '<div class="shop-panel" role="tabpanel">'
      + (t.hint ? '<p class="shop-hint">' + S.esc(t.hint) + '</p>' : '')
      + body
      + '</div>';
  }

  /**
   * 渲染（TAB 条 + 当前面板）
   *
   * 购买点击用**委托绑在容器上，且只绑一次**（见文件底部）。
   * 曾经写成每次 render 都 addEventListener，刷新三次后点一下会弹三个窗口——
   * 因为旧监听器没有随 innerHTML 消失（容器本身没被替换）。
   */
  function render(bal) {
    const empty = !allItems.length;
    view.innerHTML = (bal === null ? '' : balanceHTML(bal))
      + (empty
        ? '<div class="shop-empty">暂无在售商品</div>'
        : tabsHTML() + panelHTML());
  }

  /** 只重绘 TAB 条与面板（切 TAB 用，不动余额条） */
  function renderBody() {
    const tabsEl = view.querySelector('.shop-tabs');
    const panelEl = view.querySelector('.shop-panel');
    if (!tabsEl || !panelEl) { render(null); return; }
    tabsEl.outerHTML = tabsHTML();
    panelEl.outerHTML = panelHTML();
    bindTabs();
  }

  function bindTabs() {
    view.querySelectorAll('[data-tab]').forEach(b => {
      b.addEventListener('click', () => {
        if (b.dataset.tab === curTab) return;
        curTab = b.dataset.tab;
        renderBody();
      });
    });
  }

  /**
   * 点购买 → 下单 → 弹支付
   *
   * POST pay_create {product_id} → 拿订单 → WalletShopPay.show(d, p, onPaid)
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
    allItems = list;
    S.markFeatured(allItems);
    groups = S.groupByTab(allItems);
    // 默认停在第一个有货的 TAB：全空时停在初级，避免一进来就是空页面
    const firstWithStock = S.TABS.find(t => (groups[t.key] || []).some(p => (+p.stock || 0) > 0));
    curTab = firstWithStock ? firstWithStock.key : S.TABS[0].key;

    // 余额单独拉且**失败不影响商品展示**：能不能买到是主信息，
    // 余额只是辅助。整页因为余额接口失败而空白是最差的降级。
    let wallet = null;
    try {
      const w = await Api.call('/api/user.php?route=wallet');
      wallet = w && typeof w.balance !== 'undefined' ? w.balance : null;
    } catch (e) { wallet = null; }

    render(wallet);
    bindTabs();
  }

  load();
})();
