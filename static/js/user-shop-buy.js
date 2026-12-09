/* ============================================================
   用户端 · 点购买 → 选支付方式 → 建单（user-shop-buy.js）

   从 user-shop-page.js 拆出（2026-12-06）：那边加完渲染兜底后 236 行，
   超 200 目标线。拆的依据是职责——本文件只管「点下去之后发生什么」，
   不关心商品列表怎么拉、TAB 怎么切、卡片怎么拼。

   ## 为什么选方式与建单分成两个文件

   app_type（pc=扫码 / mobile=拉起 App）是**下单参数**，下单后就固定了
   （平台那张单已按某个产品建好），所以顺序必须是「先选 → 再建单」。
   选方式的弹窗在 user-pay-method.js，建单在 user-shop-pay-create.js，
   本文件只负责把这两步串起来并接住模块缺失的降级。

   依赖：api.js、user-wallet-shop-pay.js、user-pay-method.js、
         user-shop-pay-create.js
   ============================================================ */
'use strict';

window.ShopBuy = (() => {
  /** 轻提示：错误走 App.quietErr（common.js 公共实现，2026-12-07 重复代码自查）；
      仍保留「App 缺失就静默」的判断——提示模块挂了不能连坐购买流程 */
  // 直接调 App，不经 window.App：App 是顶层 const（common.js），浏览器不会把它
  // 挂成 window 属性，所以 `window.App && ...` 恒为假——那个守卫等于把错误提示
  // 整个吞掉（用户看不到任何失败原因，控制台也不报）。本文件在 common.js 之后加载。
  const apiErr = e => { if (App.quietErr) App.quietErr(e); };

  /**
   * 处理一次购买点击
   *
   * @param {Event}  ev      点击事件（用 closest 找 [data-buy]，支持点中卡片内部）
   * @param {Function} onPaid 支付成功后的回调（通常是页面的 load，用于刷新余额）
   * @returns {boolean} 是否确实是一次购买点击（false 时调用方可忽略）
   */
  function handleClick(ev, onPaid) {
    const btn = ev.target.closest('[data-buy]');
    if (!btn || btn.disabled) return false;
    const id = +btn.dataset.buy;
    if (!id) return false;
    if (!window.WalletShopPay || typeof window.WalletShopPay.show !== 'function') {
      apiErr(new Error('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试'));
      return true;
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
      // 余额支付走另一条链路（当场扣钱、没有收银台），见 user-shop-balance-pay.js。
      // 两条链路共用的只有「防连点」这一件事，各自在内部处理。
      if (method === 'balance') {
        if (window.ShopBalancePay) {
          btn.disabled = true;
          window.ShopBalancePay.pay({ productId: p.id }, p.name, onPaid)
            .then(() => { btn.disabled = false; });
          return;
        }
        // 模块缺失（旧缓存）：退回在线支付，绝不让按钮点了没反应
        method = '';
      }
      if (window.ShopPayCreate) window.ShopPayCreate.run(btn, p, method, onPaid);
    };
    const chooseMethod = () => {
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
      // allowBalance：只有额度包与档位月卡能用充值余额买（服务端也按这个口径
      // 校验一遍）。余额充值（topup）不出现这个选项——用余额买余额没有意义。
      const allowBalance = btn.dataset.kind === 'quota' || btn.dataset.kind === 'tier';
      window.PayMethod.choose(
        { subject: p.name, amountFen: p.amountFen, allowBalance: allowBalance }, go);
    };

    // 额度包购买前先确认退款规则（余额充值不需要，见下面 topup 分支）
    //
    // 为什么放在「选支付方式」之前而不是之后：确认是**购买的前置条件**，
    // 若等用户选完扫码/拉起 App 才要求确认，中途放弃会留下「已选方式但没单」的
    // 半截状态；而且用户已经投入了操作成本，此时拒绝更烦人。
    //
    // 为什么余额充值不弹：它不是按额度折算的商品，退款就是「退回未消费的充值
    // 余额」，一句话能说清（TAB 提示里已写明），设 3 秒门槛只是白添摩擦。
    if (btn.dataset.kind !== 'topup' && window.ShopNotice) {
      window.ShopNotice.requireConsent('shop_buy_quota', chooseMethod);
      return true;
    }
    chooseMethod();
    return true;
  }

  return { handleClick: handleClick };
})();