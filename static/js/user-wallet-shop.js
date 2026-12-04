/* ============================================================
   个人中心 · 我的钱包 —「购买商品」卡片（user-wallet-shop.js）
   ------------------------------------------------------------
   需求（2026-12-03，见 docs/商品系统设计.md）：用户在钱包页直接买商品，
   不用再去找管理员手工开额度。

   后端：
     GET  /api/user.php?route=products_public → { items:[…] }
          **只返回已上架的商品，但 stock=0 的也返回** —— 这正是需求要的：
          售罄的商品必须仍然可见（按钮置灰），否则用户会以为商品下架了，
          转而去找管理员问「那个高级月卡怎么没了」。
     POST /api/user.php?route=pay_create  body { product_id }
          → { out_trade_no, order_no, amount, pay_amount, subject,
              status, pay_url, pay_page, expire_at }
          pay_page 是平台支付页（推荐的付款入口），pay_url 只是内容串兜底

   下单之后的支付弹窗与到账轮询在 user-wallet-shop-pay.js（本文件只负责
   「有哪些商品、买哪个」，不负责「怎么付款」）。

   依赖：window.WalletCtx（user-wallet-ctx.js 先加载）、user-wallet-shop-pay.js、
         api.js、common.js
   ============================================================ */
'use strict';

window.WalletShop = (() => {
  const { T, money, apiErr } = window.WalletCtx;

  // 到账后的刷新回调：由 mount 注入（钱包页把自己的 load 传进来），
  // 不用全局函数约定——那种隐式契约在别人重构页面时会静默失效。
  let onPaidHook = null;

  /** 商品类型 → 用户能看懂的一句话（不写后端术语 tier/quota）
   *
   * 2026-12-04 最终版：商品分两类加量包，靠 **tier_mask** 区分：
   *
   *   quota + tier_mask=0  → 免费渠道的量（慢，但便宜）
   *   quota + tier_mask=8  → 高级渠道的量（快，贵约 50%）
   *   topup                → 加余额（按量付费，走免费渠道）
   *
   * 关键：普通加量包（tier_mask=0）买完**只能用免费渠道**，
   * 高级渠道需要买「高级量」包（tier_mask=8，临时解锁到包用完为止）。
   * 文案必须让用户一眼看出这个差别，否则买错必然客诉。
   */
  function kindHint(p) {
    if (p && p.kind === 'topup') return '充值到余额，按实际用量扣费（免费渠道）';
    // 档位掩码 bit3（值 8）= 开放最高档，也就是 Trae/WorkBuddy 这类高级渠道
    const pro = p && ((+p.tier_mask || 0) & 8) !== 0;
    if (pro) return '✅ 可用高级渠道（Trae / WorkBuddy，快且稳定）';
    return '⚠️ 仅免费渠道（较慢，高峰期可能排队）';
  }

  /** 额度 → 可读文案（token_limit 单位是「计费 token」） */
  function quotaHint(p) {
    const n = +(p.token_limit || 0);
    if (n <= 0) return '';
    if (n >= 100000000) return '额度 ' + (n / 100000000).toFixed(n % 100000000 === 0 ? 0 : 1) + ' 亿 token';
    return '额度 ' + Math.round(n / 10000) + ' 万 token';
  }

  /** 单个商品卡 */
  function itemCard(p) {
    const stock = +p.stock || 0;
    // 优先用后端给的 sold_out：那是显式信号，而 stock<=0 是隐含约定。
    // 约定只写在前端时，后端将来改口径（比如改成「负库存=预售」）就会静默失效。
    const soldOut = p.sold_out === true || stock <= 0;
    // 库存紧张标红：剩 1-5 份时提醒，但也别制造焦虑，所以只标数字
    const stockCls = soldOut ? 'color:#e0685f;' : stock <= 5 ? 'color:#ffa94d;' : '';
    const stockTxt = soldOut ? '已售罄' : '剩余 ' + stock + ' 份';
    // 售罄时按钮**置灰但不消失**：消失会让用户以为商品下架，
    // 置灰才能传达「卖完了、以后可能还会有」
    const btn = soldOut
      ? '<button type="button" class="btn" disabled style="opacity:.45;cursor:not-allowed;">已售罄</button>'
      : '<button type="button" class="btn primary" data-buy="' + +p.id + '">购买</button>';
    return '<div style="border:1px solid var(--line-soft);border-radius:10px;padding:14px;'
      + 'background:var(--bg-2);display:flex;flex-direction:column;gap:8px;">'
      + '<div style="display:flex;justify-content:space-between;gap:10px;align-items:baseline;">'
      + '<b style="font-size:14px;">' + T(p.name) + '</b>'
      + '<span style="font-size:17px;font-weight:800;">¥' + money((+p.price_fen || 0) / 100, 2) + '</span>'
      + '</div>'
      + (quotaHint(p) ? '<div class="hint" style="margin:0;font-size:12px;font-weight:600;">' + T(quotaHint(p)) + '</div>' : '')
      + (kindHint(p) ? '<div class="hint" style="margin:0;font-size:12px;">' + T(kindHint(p)) + '</div>' : '')
      + '<div class="hint" style="margin:0;font-size:12px;' + stockCls + '">' + T(stockTxt) + '</div>'
      + '<div style="margin-top:auto;">' + btn + '</div>'
      + '</div>';
  }

  /** 卡片外壳（未加载完时先占位，避免整页跳动） */
  function card() {
    return '<div class="card" id="shop-box">'
      + '<h2>🛒 购买商品</h2>'
      + '<p class="hint" style="margin:0;">加载中…</p></div>';
  }

  /** 渲染列表 */
  function render(container, items) {
    const list = items || [];
    const head = '<h2>🛒 购买商品</h2>';
    if (!list.length) {
      container.innerHTML = head
        + '<p class="hint" style="margin:0;">当前没有可购买的商品。'
        + '如需开通额度或充值，可联系管理员或使用下方卡密兑换。</p>';
      return;
    }
    // minmax(min(100%,240px)) 而不是固定 240px：容器比 240px 窄时轨道不会撑破卡片
    const grid = 'display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,240px),1fr));gap:12px;';
    container.innerHTML = head
      + '<div style="' + grid + '">' + list.map(itemCard).join('') + '</div>'
      + '<p class="hint" style="margin:12px 0 0;">下单后库存立即锁定，超时未付款会自动释放；'
      + '付款成功后额度/余额即时到账。</p>';
    container.querySelectorAll('[data-buy]').forEach(btn => {
      btn.addEventListener('click', () => {
        const p = list.find(x => +x.id === +btn.dataset.buy);
        if (!p || btn.disabled) return; // 连点保护：每次建单都会扣一份库存
        btn.disabled = true;
        buy(p, container);
      });
    });
  }

  /** 下单 → 交给支付弹窗 */
  async function buy(p, container) {
    let d;
    try {
      d = await Api.call('/api/user.php?route=pay_create', {
        method: 'POST', body: { product_id: +p.id }, csrf: true,
      });
    } catch (e) {
      apiErr(e);
      // 下单失败要恢复按钮：否则这一格再也点不动，用户只能刷新页面。
      // 库存不足（售罄）时顺手刷新列表，让界面与真实库存对齐。
      await reload(container);
      return;
    }
    const pay = window.WalletShopPay;
    if (!pay) {
      App.flash('支付模块未加载，请强制刷新页面（Ctrl+Shift+R）后重试', true);
      await reload(container);
      return;
    }
    pay.show(d, p, async () => {
      await reload(container);
      // 余额可能变了（充值类商品），通知钱包主控重拉统计
      if (typeof onPaidHook === 'function') onPaidHook();
    });
  }

  /** 重新拉商品列表并渲染（库存变化后调用） */
  async function reload(container) {
    if (!container) return;
    let d;
    try {
      d = await Api.call('/api/user.php?route=products_public');
    } catch (e) {
      container.innerHTML = '<h2>🛒 购买商品</h2>'
        + '<p class="hint" style="margin:0;">商品列表加载失败，稍后刷新重试。</p>';
      return;
    }
    render(container, (d && d.items) || []);
  }

  /**
   * 挂载到钱包页的容器
   * @param {HTMLElement} container 卡片容器
   * @param {Function}    onPaid    到账后回调（钱包页传自己的 load，用于重拉余额统计）
   */
  async function mount(container, onPaid) {
    if (!container) return;
    onPaidHook = typeof onPaid === 'function' ? onPaid : null;
    await reload(container);
  }

  return { card, mount, reload };
})();
