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
   * 2026-12-04 双通道体系改写：
   *
   *   tier 档位包  → 提升为付费等级（解锁高级渠道）+ 带一份 token 量
   *   quota 加量包 → 只加 token 量，**不提等级**
   *   topup 充值   → 加余额（按量付费通道）
   *
   * 关键区别必须说清：额度包不再授予档位权限（见 app/auth_part2.go
   * 的 2026-12-04 口径）。免费用户买加量包只能用免费渠道的模型，
   * 想用 Trae/WorkBuddy 这类高级渠道必须买档位包。文案若含糊，
   * 用户会以为买了加量包就能用高级模型，那是必然的客诉。
   */
  function kindHint(k) {
    if (k === 'tier') return '升级为付费会员，解锁全部高级渠道 + 含 token 额度';
    if (k === 'quota') return '只增加 token 额度（不升级等级，仅能用当前等级渠道）';
    if (k === 'topup') return '充值到余额，按实际用量扣费';
    return '';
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
      + (kindHint(p.kind) ? '<div class="hint" style="margin:0;font-size:12px;">' + T(kindHint(p.kind)) + '</div>' : '')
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
