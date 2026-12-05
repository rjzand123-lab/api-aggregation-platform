/* ============================================================
   个人中心 · 购买商品 — 支付弹窗与到账轮询（user-wallet-shop-pay.js）

   为什么从 user-wallet-shop.js 拆出：那边已经 213 行，超 200 目标线。
   拆的依据是职责边界清晰——本文件只做「下单成功之后」的事：
   展示支付链接、复制、轮询到账、到账后通知调用方刷新。
   它不关心商品长什么样、也不决定买什么。

   关于付款入口：跳的是**平台支付页** /pay/{order_no}，不是 pay_url。
   平台文档写明 pay_url「不保证是可跳转网址」——支付宝当面付给的是
   https://qr.alipay.com/... 内容串（需自行渲染成二维码），微信 Native
   给的是 weixin:// 协议（浏览器直接打不开），只有电脑/手机网站支付才是
   跳转网址。支付页按设备给对应入口（扫码 / 直接打开），两种设备都能付，
   二维码由平台渲染，本站不生成也不需要解析任何二维码。

   后端：
     POST ?route=pay_create body { product_id } → { out_trade_no, order_no, pay_page, … }
     POST ?route=pay_status body { out_trade_no } → { status, paid }

   依赖：window.WalletCtx、api.js、common.js（App.modal / App.copyText）
   ============================================================ */
'use strict';

window.WalletShopPay = (() => {
  const { T, money } = window.WalletCtx;

  // 轮询间隔与次数上限：平台回调通常几秒内到，给 5 分钟足够；
  // 超过就停，避免用户把钱包页挂一夜、每 3 秒查一次单把限速打满。
  const POLL_MS = 3000;
  const POLL_MAX = 100; // 100 × 3s ≈ 5 分钟

  /**
   * 轮询订单状态
   *
   * 用 setTimeout 递归而不是 setInterval：查单是「主动打平台」，
   * 网络慢时 setInterval 会让请求堆叠（前一个还没回、后一个又发），
   * 既浪费也容易触发限速。递归保证「上一次结束后再等下一次」。
   *
   * @param {string}   outTradeNo 我方订单号
   * @param {HTMLElement} el      状态文本节点（弹窗关闭后脱离文档 → 自动停止）
   * @param {Function} close      关闭弹窗
   * @param {Function} onPaid     到账后回调（刷新列表与余额）
   */
  function poll(outTradeNo, el, close, onPaid) {
    let n = 0;
    const tick = async () => {
      n++;
      // 弹窗已被用户关掉（元素脱离文档）就停止轮询，不再打扰
      if (!el || !document.body.contains(el)) return;
      if (n > POLL_MAX) {
        el.textContent = '未检测到付款。若已付款请稍后刷新钱包查看，或联系管理员核对订单。';
        return;
      }
      let s = null;
      try {
        // silent：轮询失败不该每 3 秒弹一次红条
        s = await Api.call('/api/user.php?route=pay_status', {
          method: 'POST', body: { out_trade_no: outTradeNo }, csrf: true,
        }, true);
      } catch (e) { s = null; }
      if (s && s.paid) {
        el.innerHTML = '<b style="color:#4dd4ac;">付款成功，正在刷新…</b>';
        setTimeout(() => {
          if (typeof close === 'function') close();
          if (typeof onPaid === 'function') onPaid();
        }, 900);
        return;
      }
      if (s && (s.status === 'CLOSED' || s.status === 'REFUNDED')) {
        el.textContent = '订单已关闭（超时未付）。库存已释放，可重新下单。';
        if (typeof onPaid === 'function') onPaid();
        return;
      }
      el.textContent = '等待付款…（已检查 ' + n + ' 次）';
      setTimeout(tick, POLL_MS);
    };
    setTimeout(tick, POLL_MS);
  }

  /**
   * 支付弹窗
   * @param {object}   d     pay_create 的返回
   * @param {object}   p     商品行（标题回退用）
   * @param {Function} onPaid 到账/关闭后的回调
   */
  function show(d, p, onPaid) {
    // 平台明确说这笔单现在付不了（can_pay=false）就别展示收银台
    //
    // 文档 4.1：幂等重试可能拿回一张**已过期**的原订单，此时 pay_url 是空串、
    // can_pay 为 false。若照常弹出「打开支付页」，用户点进去看到的是一张
    // 已关闭的单，付不了也不知道为什么。这里直接说清楚并让他重新下单。
    //
    // 只在平台**明确**返回 false 时走这条路：can_pay 缺失（旧平台版本）时
    // 不下发该字段，前端按原行为当作能付，不能凭空拒付。
    if (d && d.can_pay === false) {
      App.modal(
        '<div class="modal" style="max-width:480px;">'
        + '<button class="modal-close" data-close>×</button>'
        + '<h3>这笔订单已不能支付</h3>'
        + '<p class="modal-sub">订单号 ' + T(d.out_trade_no) + '</p>'
        + '<p class="hint" style="margin:0 0 10px;">平台返回该订单已过期或已关闭，'
        + '收银台不再可用。请关闭本窗口后重新下单，新订单会重新生成支付入口。</p>'
        + '<div class="modal-actions"><button type="button" class="btn ghost" data-close>知道了</button></div>'
        + '</div>');
      // 让调用方刷新列表与余额：库存/余额的展示要与真实状态对齐
      if (typeof onPaid === 'function') onPaid();
      return;
    }
    // 微信 JSAPI（微信内置浏览器）：平台返回的是调起参数，不是二维码。
    //
    // 文档 4.6 写死两件事：这类订单 pay_url **恒为空串**（没有可扫的码），
    // 且 jsapi 对象必须**原样**交给 WeixinJSBridge——字段名大小写都不能改，
    // 改了会调起失败且没有任何错误提示。paySign 由平台算好（需要商户私钥），
    // 我方不参与签名。
    if (d && d.jsapi) {
      if (window.PayWechat) {
        window.PayWechat.show(d, p, onPaid, poll);
      } else {
        // 模块缺失（缓存旧版）：明确告知而不是静默无反应
        App.flash('微信支付模块未加载，请强制刷新页面（Ctrl+F5）后重试', true);
      }
      return;
    }
    // 优先平台支付页（/pay/{order_no}）：它是唯一「两种设备都能付」的入口。
    // pay_page 为空（老后端或平台没回单号）才退回 pay_url——那对当面付
    // 只是内容串、对微信是 weixin:// 协议，都跳不过去，所以同时保留复制。
    const page = String(d.pay_page || '');
    const url = page || String(d.pay_url || '');
    // 展示口径用实付（含平台附加费）：只显示订单金额的话，用户会看到
    // 「应付 6 元」，到收银台却要付 6.3 元。pay_amount 缺失时退回 amount。
    const payFen = +(d.pay_amount || d.amount || 0);
    const close = App.modal(
      '<div class="modal" style="max-width:480px;">'
      + '<button class="modal-close" data-close>×</button>'
      + '<h3>支付 ¥' + money(payFen / 100, 2) + '</h3>'
      + '<p class="modal-sub">' + T(d.subject || (p && p.name) || '') + ' · 订单号 ' + T(d.out_trade_no) + '</p>'
      + '<p class="hint" style="margin:0 0 10px;">'
      + '点击「打开支付页」前往平台收银台完成付款：电脑显示二维码供手机扫，'
      + '手机显示「打开支付宝/微信」按钮，二维码由支付平台展示。</p>'
      + '<div style="display:flex;gap:8px;flex-wrap:wrap;margin-bottom:10px;">'
      + '<a class="btn primary" href="' + T(url || '#') + '" target="_blank" rel="noopener noreferrer"'
      + ' style="text-decoration:none;">打开支付页</a>'
      + '<button type="button" class="btn ghost" id="pay-copy">复制支付链接</button>'
      + '</div>'
      + '<p class="hint" id="pay-state" style="margin:0;">等待付款…（本页会自动检查到账，可关闭此窗口）</p>'
      + '<div class="modal-actions"><button type="button" class="btn ghost" data-close>稍后再付</button></div>'
      + '</div>');

    const copyBtn = document.getElementById('pay-copy');
    if (copyBtn) copyBtn.addEventListener('click', () => App.copyText(url));

    poll(d.out_trade_no, document.getElementById('pay-state'), close, onPaid);
  }

  return { show, poll };
})();