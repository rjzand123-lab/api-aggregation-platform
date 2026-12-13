/* ============================================================
   用户端 · 购买商品页主控（user-shop-page.js）

   拉数据 → 渲染 TAB 与卡片 → 绑定购买点击。
   卡片 HTML 在 user-shop.js，支付弹窗在 user-wallet-shop-pay.js，
   额度包说明在 user-shop-plan-note.js。
   余额条与 TAB 面板 HTML 在 user-shop-panel.js（纯格式化，原文件 216 行，
   把「一块面板长什么样」拆出去后本文件只剩取数与状态切换）。

   TAB 状态不放 URL：商城是「逛一下决定买什么」，很少需要分享
   「我在高级 TAB」，放 URL 要处理 pushState 与后退键，收益为零。
   ============================================================ */
(function () {
  'use strict';

  const S = window.UserShop;
  const P = window.UserShopPanel;
  const view = document.getElementById('shop-view');
  if (!view || !S || !P) return;

  let curTab = 'tier1';  // 切 TAB 不重新请求
  let allItems = [];
  let groups = {};

  /** 异常对象的可读文案（后端错误可能是字符串也可能是对象，见 api.js） */
  function errMsg(e) { return S.esc((e && e.message) || '未知错误'); }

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
    // 自定义额度包（2026-12-08）：每次重绘都要重绑，DOM 已被替换
    if (window.UserShopCustomQuota) window.UserShopCustomQuota.bind(load);
    // 变量表的「复制这段话去问 AI」按钮（2026-12-08）：同样每次重绘要重绑
    if (window.ShopPlanVars) window.ShopPlanVars.bind();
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
    view.innerHTML = (bal === null ? '' : P.balanceHTML(bal))
      + (empty
        ? '<div class="shop-empty">暂无在售商品</div>' + P.customHTML(true)
        : S.tabsHTML(groups, curTab) + P.panelHTML(curTab, groups));
    bindCustom();
  }

  /** 只重绘 TAB 条与面板（切 TAB 用，不动余额条） */
  function renderBody() {
    const tabsEl = view.querySelector('.shop-tabs');
    const panelEl = view.querySelector('.shop-panel');
    if (!tabsEl || !panelEl) { render(null); return; }
    tabsEl.outerHTML = S.tabsHTML(groups, curTab);
    panelEl.outerHTML = P.panelHTML(curTab, groups);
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
    // 版本按钮排在最前：它在卡片内部，与对比/购买互斥。
    // 不先拦掉的话，点版本会继续往下走，被 [data-buy] 的 closest 匹配到
    // 外层按钮（若将来把版本按钮放进购买区）而误弹支付窗。
    if (window.ShopVers && window.ShopVers.handleClick(ev, allItems)) return;
    // 对比按钮与购买按钮是两条独立流程：先识别对比，找不到商品时再
    // 交给购买处理。不能用 [data-buy] 的同一套选择器，否则会误弹支付窗。
    const cmpBtn = ev.target.closest('[data-compare]');
    if (cmpBtn && window.ShopCompare) {
      const id = +cmpBtn.dataset.compare;
      const product = allItems.find(x => +x.id === id);
      if (product) window.ShopCompare.open(product);
      return;
    }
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

    // 三段数据并发拉（2026-12-07 性能治理）。
    //
    // 原先 products_public → wallet → plan_pricing 是串行 await：三个 RTT
    // 叠起来，手机网络上光排队就多出 200ms 以上，而三者**互不依赖**——
    // 商品列表不参与余额计算，定价基准也不依赖商品数据。并发后总耗时≈最慢
    // 的那一个，而不是三者之和。
    //
    // 降级语义必须逐段保留，所以用一个 catch 把各段失败收敛成「该段自己的
    // 返回值」，而不是 Promise.all 直接整体 reject：
    //   - 商品失败是致命的（页面上没有东西可买），由下面的 if 判空后走
    //     「商品加载失败」文案并 return，不能落到渲染段；
    //   - 余额失败**不影响商品展示**（余额只是辅助信息，整页因它空白是最差
    //     的降级），失败即 null，渲染时余额条不显示；
    //   - 定价基准失败不抛错（ShopPlanNote.preload 内部已 catch 并降级成
    //     「换算依据加载中」），所以这里不用额外兜底。
    //
    // 用 .catch 把失败包成 { ok:false } 而不是让 Promise.all 短路：短路会让
    // 另外两个已经发出的请求结果被丢掉，也就分不清「商品失败」还是「余额
    // 失败」，失败文案会张冠李戴。
    const pick = p => p.then(v => ({ ok: true, v }), e => ({ ok: false, e }));
    // 定价基准的请求与商品/余额同时发出，但**等结果**要放在渲染前（见下方
    // await planP）：不 await 会先渲染「换算依据加载中」再跳成真实数字。
    const planP = (window.ShopPlanNote && window.ShopPlanNote.preload)
      ? window.ShopPlanNote.preload()
      : Promise.resolve(false);
    const [rProd, rWal] = await Promise.all([
      pick(Api.call('/api/user?route=products_public')),
      pick(Api.call('/api/user?route=wallet')),
    ]);

    if (!rProd.ok) {
      showError('商品加载失败：' + errMsg(rProd.e), false);
      return;
    }
    const d = rProd.v;
    allItems = (d && d.items) || [];
    // 自定义额度包的换算上下文（2026-12-08）：用户档位、跨档倍率表、
    // 单笔上下限全由后端下发。**必须在渲染前配置**——晚一步就会先画出
    // 一个算不出数的空框，再跳成真实数字（用户看到的是「金额闪了一下」）。
    // 配置失败不报错：模块自己会整块不显示，其余页面照常可用。
    if (window.UserShopCustomQuota) {
      window.UserShopCustomQuota.configure(d && d.estimate);
    }

    let wallet = null;
    if (rWal.ok) {
      const w = rWal.v;
      wallet = w && typeof w.balance !== 'undefined' ? w.balance : null;
      // 余额支付要的是「充值余额」而不是总余额（赠送额不能买包），
      // 判据只在这里交一次，弹窗与下单都用它，避免两处各算一遍。
      if (window.ShopBalancePay) window.ShopBalancePay.setWallet(w || {});
    }

    // 渲染段整体兜底（2026-12-06）：markFeatured / groupByTab / cardHTML /
    // ShopPlanNote.cardHTML 全部依赖商品字段的形状（token_limit、tier_mask…），
    // 任一字段异常都会冒到 load()，而 load() 是 IIFE 里裸调用的、没人接 →
    // 「加载中…」永久留在页面上。
    //
    // 不包住整个 load：取数据那两段各自已有失败收敛（pick()），且失败文案
    // 不同（「商品加载失败」/ 静默降级），混在一起会让用户分不清是网络还是
    // 页面本身的问题。
    // 渲染前等基准到达（preload 内部已 catch，失败只会降级成「加载中」文案，
    // 不会抛到这里）。这一步与上面两个请求是并发发出的，不额外占用一个 RTT。
    await planP;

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