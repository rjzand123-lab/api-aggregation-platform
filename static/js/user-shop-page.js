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

  /** 异常对象的可读文案（后端错误可能是字符串也可能是对象，见 api.js） */
  function errMsg(e) { return S.esc((e && e.message) || '未知错误'); }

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
    // 退款规则常驻入口：确认弹窗按版本只强制一次，但规则必须**随时可查**——
    // 只在购买时弹一次就等于「买完就查不到」，与「显著提示」的要求相悖。
    // 余额档不挂：余额退款不按额度折算，一句话即可说清（见 TABS.hint）。
    const refundLink = (curTab !== 'topup' && window.ShopNotice)
      ? '<p class="shop-refund-link"><a href="#" id="shop-refund-rules">'
        + '退款与违规处理规则</a></p>'
      : '';
    return '<div class="shop-panel" role="tabpanel">'
      + (t.hint ? '<p class="shop-hint">' + S.esc(t.hint) + '</p>' : '')
      + customHTML(curTab === 'topup')
      + relook
      + refundLink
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
    const refundEl = document.getElementById('shop-refund-rules');
    if (refundEl && window.ShopNotice) {
      refundEl.addEventListener('click', ev => {
        ev.preventDefault();
        window.ShopNotice.openFull();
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

  // 首次访问弹一次定价变更说明（已读存服务端，换设备也不再弹）
  if (window.PricingNotice) window.PricingNotice.show();

  // 购买点击：委托绑在容器上且**只绑一次**（容器不重绘，只有面板被换）。
  //
  // 曾写成每次 render 都 addEventListener，刷新三次后点一下会弹三个窗口。
  // 具体流程在 user-shop-buy.js（选支付方式 → 建单 → 弹支付窗）。
  view.addEventListener('click', function (ev) {
    if (!window.ShopBuy) return; // 模块缺失（旧缓存）时不报错，只是点不动
    window.ShopBuy.handleClick(ev, load);
  });

  /**
   * 失败态：**必须显式替换掉「加载中…」**
   *
   * view 的初始内容就是那句「加载中…」（见 shop.html）。中途抛错而没人
   * 接住时，它会永久留在页面上——用户看到转圈转到底、没有任何提示，只能
   * 去猜是缓存挂了还是数据库挂了。把「出错了」说成人话，是排查成本的分水岭。
   *
   * @param {string}  msg   可读文案
   * @param {boolean} retry 是否给重试入口（渲染失败可原地重试，省一次 F5）
   */
  function showError(msg, retry) {
    view.innerHTML = '<div class="shop-empty">' + msg
      + (retry ? '<br><a href="#" id="shop-retry">点此重试</a>' : '') + '</div>';
    if (!retry) return;
    const el = document.getElementById('shop-retry');
    if (el) el.addEventListener('click', ev => { ev.preventDefault(); load(); });
  }

  async function load() {
    view.innerHTML = '<div class="shop-empty">加载中…</div>';
    let list;
    try {
      const d = await Api.call('/api/user.php?route=products_public');
      list = (d && d.items) || [];
    } catch (e) {
      showError('商品加载失败：' + errMsg(e), false);
      return;
    }
    allItems = list;

    // 余额单独拉且**失败不影响商品展示**：能不能买到是主信息，
    // 余额只是辅助。整页因为余额接口失败而空白是最差的降级。
    let wallet = null;
    try {
      const w = await Api.call('/api/user.php?route=wallet');
      wallet = w && typeof w.balance !== 'undefined' ? w.balance : null;
    } catch (e) { wallet = null; }

    // 定价基准须在渲染前拿到，详见 ShopPlanNote.preload（不 await 会闪一下）。
    // 失败不抛错（preload 内部已 catch），所以不需要额外兜底。
    if (window.ShopPlanNote && window.ShopPlanNote.preload) await window.ShopPlanNote.preload();

    // 渲染段整体兜底（2026-12-06）：markFeatured / groupByTab / cardHTML /
    // ShopPlanNote.cardHTML 全部依赖商品字段的形状（token_limit、tier_mask…），
    // 任一字段异常都会冒到 load()，而 load() 是 IIFE 里裸调用的、没人接 →
    // 「加载中…」永久留在页面上。
    //
    // 不包住整个 load：取数据那两段已有各自的 try/catch，且失败文案不同
    // （「商品加载失败」/ 静默降级），混在一起会让用户分不清是网络还是页面问题。
    try {
      S.markFeatured(allItems);
      groups = S.groupByTab(allItems);
      // 默认停在第一个有货的 TAB：全空时停在初级，避免一进来就是空页面
      const firstWithStock = S.TABS.find(t => (groups[t.key] || []).some(p => (+p.stock || 0) > 0));
      curTab = firstWithStock ? firstWithStock.key : S.TABS[0].key;
      render(wallet);
      bindTabs();
    } catch (e) {
      // 出错时把「加载中…」换成可读文案 + 重试入口，并留下原始异常供排查
      showError('页面渲染出错：' + errMsg(e), true);
      if (window.console && console.error) console.error('购买页渲染失败', e);
    }
  }

  load();
})();