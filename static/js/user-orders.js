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

    view.querySelectorAll('[data-cancel]').forEach(b => {
      b.addEventListener('click', () => cancel(b));
    });

    view.querySelectorAll('[data-refund]').forEach(b => {
      b.addEventListener('click', () => applyRefund(b));
    });
  }

  /**
   * 申请退款（2026-12-07）
   *
   * ## 为什么必须先二次确认
   *
   * 提交后进入人工审核队列：运营会按「该订单额度已用比例」算出可退金额，
   * 反复提交/撤回只会增加人工成本（后端幂等，重复提交返回已有那条）。
   * 这是一个不可撤销的流程起点，且按钮紧挨着「支付于…」的说明文字，
   * 误触代价是给运营多派一条工单。
   *
   * ## 为什么原因可选
   *
   * 原因只是给审核人的补充信息，不是判据（判据是服务端算的金额 + 政策）。
   * 强制填理由会让用户随手打「1」，反而降低信息质量；留空时后端存空串。
   */
  function applyRefund(btn) {
    if (btn.disabled) return;
    const no = btn.dataset.refund;
    App.confirmDialog(
      '提交后将进入人工审核：按该订单额度已用比例折算可退金额，已用部分不退。'
      + '审核通过后由客服线下退款，不会自动退回支付渠道。',
      () => doApplyRefund(btn, no),
    );
  }

  async function doApplyRefund(btn, no) {
    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '提交中…';
    try {
      const d = await Api.call('/api/user.php?route=user_refund_apply', {
        method: 'POST',
        body: { out_trade_no: no },
        csrf: true,
      });
      App.flash(d && d.duplicated ? '已提交过退款申请，请等待审核' : '退款申请已提交，请等待审核');
      load();
    } catch (e) {
      App.flash((e && e.message) || '提交失败', true);
      // 失败也刷新：可能是订单状态刚好变了（例如已退款），刷新让用户看到真相
      load();
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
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
  function repay(btn) {
    if (btn.disabled) return;
    const no = btn.dataset.repay;
    // 与购买页同一套逻辑：app_type 是下单参数，必须先选再建单。
    // 续付本质是「重新建一笔」，所以同样需要问用户用扫码还是拉起 App。
    if (!window.PayMethod || typeof window.PayMethod.choose !== 'function') {
      doRepay(btn, no, '');
      return;
    }
    window.PayMethod.choose({ subject: '续付订单' }, m => doRepay(btn, no, m));
  }

  async function doRepay(btn, no, appType) {
    const old = btn.textContent;
    btn.disabled = true;
    btn.textContent = '下单中…';
    try {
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

  /**
   * 取消未支付订单
   *
   * ## 为什么值得做
   *
   * 库存是「下单即扣」的。用户反悔后，那份货要等 expire_at 到期（30 分钟）
   * 才由扫单任务归还。这半小时里货架显示售罄、别人买不到——只是一个人
   * 点了下单没付钱，却让一件商品白等半小时。
   *
   * 用户主动取消能立刻放回库存。
   *
   * ## 为什么必须二次确认
   *
   * 取消后这张单**不能再付**（要重新下单，价格可能已变）。这是一个不可
   * 逆动作，且按钮就在「继续支付」旁边——误触代价不小。
   */
  function cancel(btn) {
    if (btn.disabled) return;
    const no = btn.dataset.cancel;
    // App.confirmDialog 是回调式（msg, onOk），不是 Promise
    App.confirmDialog(
      '取消后订单将关闭，库存立即释放。若还想购买需要重新下单（价格可能已调整）。',
      () => doCancel(btn, no),
    );
  }

  async function doCancel(btn, no) {
    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '取消中…';
    try {
      await Api.call('/api/user.php?route=pay_cancel', {
        method: 'POST', body: { out_trade_no: no }, csrf: true,
      });
      App.flash('订单已取消，库存已释放');
      load();
    } catch (e) {
      App.flash((e && e.message) || '取消失败', true);
      // 失败时也刷新：可能是「刚好付款成功」导致取消被拒，
      // 刷新让用户看到真实状态而不是一个失效的按钮
      load();
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
  }

  load();
})();
