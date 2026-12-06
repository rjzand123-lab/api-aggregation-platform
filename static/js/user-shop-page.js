/* ============================================================
   用户端 · 购买商品页主控（user-shop-page.js）

   拉数据 → 渲染 TAB 与卡片 → 绑定购买点击。
   卡片 HTML 在 user-shop.js，支付弹窗在 user-wallet-shop-pay.js，
   额度包说明在 user-shop-plan-note.js。

   TAB 状态不放 URL：商城是「逛一下决定买什么」，很少需要分享
   「我在高级 TAB」，放 URL 要处理 pushState 与后退键，收益为零。
   ============================================================ */
(function () {
  'use strict';

  const S = window.UserShop;
  // W = WalletCtx：余额用它 money（接受元），与 S.money（分→元）区分
  const W = window.WalletCtx;
  const view = document.getElementById('shop-view');
  if (!view || !S) return;

  let curTab = 'tier1';  // 切 TAB 不重新请求
  let allItems = [];
  let groups = {};

  function apiErr(e) {
    if (window.App && App.flash) App.flash((e && e.message) || '操作失败', true);
  }

  /** 余额条：balance 本身是元，不能用 S.money（分→元），price_fen 才是分 */
  function balanceHTML(bal) {
    return '<div class="shop-balance">'
      + '<span>当前余额 <b>¥' + W.money(bal, 2) + '</b></span>'
      + '<a href="wallet.html">去钱包充值 →</a>'
      + '</div>';
  }

  // TAB 条 HTML 在 user-shop.js（纯格式化模块，无状态、不发请求）

  /** 自定义金额充值（只在余额 TAB 出现；模块缺失返回空串，不影响预设商品） */
  function customHTML(isTopup) {
    if (!window.UserShopCustom) return '';
    return window.UserShopCustom.section(isTopup);
  }

  /** 当前 TAB 的面板：提示语 + 自定义充值 + 卡片网格 */
  function panelHTML() {
    const t = S.TABS.find(x => x.key === curTab) || S.TABS[0];
    // 同档内按价格升序：用户决策路径是「我预算多少」，
    // 按价格排比按 id 排更贴近真实选择顺序。
    const items = (groups[t.key] || []).slice()
      .sort((a, b) => (+a.price_fen || 0) - (+b.price_fen || 0));
    const body = items.length
      ? '<div class="shop-grid">' + items.map(S.cardHTML).join('') + '</div>'
      : '<div class="shop-empty">这一档暂时没有在售商品</div>';
    // 说明与对照只挂额度包档位：充值不产生额度包，包内折算对充值用户是噪音
    const note = (curTab !== 'topup' && items.length && window.ShopPlanNote)
      ? window.ShopPlanNote.cardHTML(items)
      : '';
    // 重看入口：弹窗只弹一次，用户想再确认计价规则时点这里
    const relook = (curTab !== 'topup' && window.PricingNotice)
      ? '<p class="shop-relook"><a href="#" id="shop-relook-pricing">'
        + '额度包是怎么算的？</a></p>'
      : '';
    return '<div class="shop-panel" role="tabpanel">'
      + (t.hint ? '<p class="shop-hint">' + S.esc(t.hint) + '</p>' : '')
      + customHTML(curTab === 'topup')
      + relook
      + body
      + note
      + '</div>';
  }

  /** 绑定自定义充值（每次重绘后重绑：面板节点被 outerHTML 替换了） */
  function bindCustom() {
    // 重看定价说明（每次重绘后要重绑，节点被替换了）
    const relook = document.getElementById('shop-relook-pricing');
    if (relook && window.PricingNotice) {
      relook.addEventListener('click', ev => {
        ev.preventDefault();
        window.PricingNotice.openAgain();
      });
    }
    if (window.UserShopCustom) window.UserShopCustom.bind(load);
  }

  /**
   * 渲染（TAB 条 + 当前面板）
   *
   * 购买点击用委托绑在容器上且只绑一次：曾写成每次 render 都
   * addEventListener，刷新三次后点一下会弹三个窗口（容器没被替换，
   * 旧监听器不会消失）。
   */
  function render(bal) {
    const empty = !allItems.length;
    // 商品全空时仍保留自定义充值：预设商品是管理员配的，而「充多少钱」
    // 是用户自己的事——全店没上架商品不代表用户不该能充值。
    // （此前这里只显示一句「暂无在售商品」，等于把充值入口一起关掉了。）
    view.innerHTML = (bal === null ? '' : balanceHTML(bal))
      + (empty
        ? '<div class="shop-empty">暂无在售商品</div>' + customHTML(true)
        : S.tabsHTML(groups, curTab) + panelHTML());
    bindCustom();
  }

  /** 只重绘 TAB 条与面板（切 TAB 用，不动余额条） */
  function renderBody() {
    const tabsEl = view.querySelector('.shop-tabs');
    const panelEl = view.querySelector('.shop-panel');
    if (!tabsEl || !panelEl) { render(null); return; }
    tabsEl.outerHTML = S.tabsHTML(groups, curTab);
    panelEl.outerHTML = panelHTML();
    bindTabs();
    bindCustom();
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
    // 先选支付方式再下单（2026-12-05）
    //
    // app_type 是**下单参数**，下单后就固定了（平台那张单已按某个产品建好）。
    // 所以「选扫码还是拉起 App」必须在建单之前问，不能等建完单再改。
    //
    // 为什么让用户选而不是按 UA 猜：用户可能用手机浏览器打开电脑版页面
    // （想扫码让另一台设备付），也可能在电脑上想用手机 App 付。猜错的
    // 后果是点了没反应且不知道为什么——一次点击换确定性。
    const p = { id: id, name: btn.dataset.name || '', amountFen: +btn.dataset.amount || 0 };
    const go = method => {
      if (window.ShopPayCreate) window.ShopPayCreate.run(btn, p, method, load);
    };
    if (!window.PayMethod || typeof window.PayMethod.choose !== 'function') {
      // 模块缺失（浏览器缓存了旧版）：传空 app_type，即**不指定设备**。
      //
      // 为什么不回退到按 UA 猜：平台文档明确「不建议自己按 UA 猜」——
      // iPad（iPadOS 13+ 默认发桌面 UA）、安卓平板、精简 UA 的浏览器都会
      // 判错，而判错的后果是支付宝报「请在电脑上操作」，用户只觉得网站坏了。
      // 不传则维持平台原有选路，至少不会给出一张打不开的收银台。
      go('');
      return;
    }
    window.PayMethod.choose({ subject: p.name, amountFen: p.amountFen }, go);
  }
  // 首次访问弹一次定价变更说明（已读存服务端，换设备也不再弹）
  if (window.PricingNotice) window.PricingNotice.show();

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

    // 定价基准须在渲染前拿到，详见 ShopPlanNote.preload（不 await 会闪一下）
    if (window.ShopPlanNote && window.ShopPlanNote.preload) await window.ShopPlanNote.preload();
    render(wallet);
    bindTabs();
  }

  load();
})();