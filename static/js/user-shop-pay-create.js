/* ============================================================
   用户端 · 建单并拉起支付（user-shop-pay-create.js）

   从 user-shop-page.js 拆出（2026-12-05）：那边加完支付方式选择后
   225 行，超 200 目标线。拆的依据是职责——本文件只做「拿定方式后
   建单 + 弹支付窗」，不关心商品列表、TAB 与筛选。

   ## 为什么建单与「选方式」分开

   app_type（pc=扫码 / mobile=拉起 App）是**下单参数**，下单后就固定了。
   所以顺序必须是「先选 → 再建单」。选方式的弹窗在 user-pay-method.js，
   本文件接收它给出的结论。

   依赖：api.js、common.js、user-wallet-shop-pay.js
   ============================================================ */
'use strict';

window.ShopPayCreate = (() => {
  /**
   * 按选定方式建单并拉起支付
   *
   * @param {HTMLElement} btn      购买按钮（用于禁用防连点）
   * @param {object}      p        { id, name, amountFen }
   * @param {string}      appType  pc（扫码）/ mobile（拉起 App）
   * @param {Function}    onDone   到账或关单后的回调（页面刷新用）
   */
  async function run(btn, p, appType, onDone) {
    // 下单期间禁用按钮：重复点击会建出多张订单（库存被占用两次，
    // 且用户可能付两笔）。恢复放在 finally，失败也要能再点。
    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '下单中…';
    try {
      const d = await Api.call('/api/user.php?route=pay_create', {
        method: 'POST',
        body: { product_id: p.id, app_type: appType },
        csrf: true,
      });
      if (!window.WalletShopPay || typeof window.WalletShopPay.show !== 'function') {
        App.flash('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试', true);
        return;
      }
      window.WalletShopPay.show(d, { id: p.id, name: p.name }, onDone);
    } catch (e) {
      App.flash((e && e.message) || '下单失败', true);
      // 库存不足/商品下架时顺手刷新，让界面与真实库存对齐
      if (typeof onDone === 'function') onDone();
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
  }

  /**
   * 自定义额度包建单（2026-12-08）
   *
   * 与 run 的差别只有两处：下单参数不同、没有「商品库存」可刷新。
   * 复用同一个按钮禁用/恢复骨架，避免两处各写一份防连点逻辑——
   * 那种重复最终必然有一处漏掉「finally 里恢复」。
   *
   * @param {HTMLElement} btn  提交按钮（防连点用）
   * @param {object}      p    { tier, name, payFen, version } + { amount } 或 { tokens }
   * @param {Function}    onDone 到账后的刷新回调
   */
  function runCustom(btn, p, onDone) {
    if (!p || !p.tier) return;
    // 与预设包同一条前置链：先确认退款规则，再让用户选付款设备。
    // 自定义包**也是额度包**，退款规则完全一样，跳过确认等于给了
    // 一条「不用确认就能买额度包」的旁路。
    const choose = () => {
      const go = method => {
        // 余额支付（2026-12-08）：自定义额度包与预设包一样，都能用充值余额买。
        // 走另一条链路——当场扣钱、没有收银台，见 user-shop-balance-pay.js。
        if (method === 'balance' && window.ShopBalancePay) {
          const label = btn.textContent;
          btn.disabled = true;
          btn.textContent = '扣款中…';
          window.ShopBalancePay.pay(
            { tier: p.tier, tokens: p.tokens, amount: p.amount, version: p.version },
            p.name, onDone,
          ).then(() => {
            btn.disabled = false;
            btn.textContent = label;
          });
          return;
        }
        createCustom(btn, p, method === 'balance' ? '' : method, onDone);
      };
      if (!window.PayMethod || typeof window.PayMethod.choose !== 'function') {
        go(''); // 模块缺失：不指定设备，维持平台原有选路（见 user-shop-buy.js）
        return;
      }
      window.PayMethod.choose(
        { subject: p.name, amountFen: p.payFen || 0, allowBalance: true }, go);
    };
    if (window.ShopNotice && window.ShopNotice.requireConsent) {
      window.ShopNotice.requireConsent('shop_buy_quota', choose);
      return;
    }
    choose();
  }

  async function createCustom(btn, p, appType, onDone) {
    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '下单中…';
    try {
      // 只传用户填的那一个数：金额或额度。另一个由服务端按公式算，
      // 前端算出的 token 仅用于展示，绝不作为下单依据（可被篡改）。
      const body = { custom_tier: p.tier, app_type: appType || '' };
      // 版本（2026-12-08）：决定服务端用哪个基准标定额度。
      // 服务端会用同一组常量重算，前端传的只用于「选哪版」，不参与计算。
      if (p.version) body.custom_version = p.version;
      if (p.tokens > 0) body.tokens = p.tokens;
      else body.amount = p.amount;
      const d = await Api.call('/api/user.php?route=pay_create', {
        method: 'POST', body: body, csrf: true,
      });
      if (!window.WalletShopPay || typeof window.WalletShopPay.show !== 'function') {
        App.flash('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试', true);
        return;
      }
      window.WalletShopPay.show(d, { id: 0, name: p.name }, onDone);
    } catch (e) {
      App.flash((e && e.message) || '下单失败', true);
      if (typeof onDone === 'function') onDone();
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
  }

  return { run: run, runCustom: runCustom };
})();