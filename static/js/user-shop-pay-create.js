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

  return { run };
})();
