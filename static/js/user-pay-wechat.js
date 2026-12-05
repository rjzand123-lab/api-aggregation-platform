/* ============================================================
   微信内浏览器支付（user-pay-wechat.js）

   从 user-wallet-shop-pay.js 拆出（2026-12-05）：那边加完 JSAPI 分支后
   233 行，职责变成「两种完全不同的支付形态」——二维码/支付页与微信调起。
   拆的依据是失败面不同：前者怕支付页打不开，后者怕 WeixinJSBridge 调不起。

   ## 平台契约（文档 4.6）

   下单时传了 openid 就走 JSAPI：pay_url **恒为空串**（没有可扫的码），
   另给一个 jsapi 对象。该对象必须**原样**交给 WeixinJSBridge——
   字段名大小写敏感（appId 不是 appid），改了会调起失败且没有任何错误提示。
   paySign 由平台算好（需要商户私钥），我方不参与签名。

   ## 发货依据

   前端回调的 err_msg 只是前端结果。**发货依据只能是回调或查单的 PAID**，
   所以这里拿到 ok 也只提示「正在确认」，真正的到账由轮询判定。

   依赖：window.WalletCtx（T / money）、common.js（App.modal / App.copyText / App.flash）
   ============================================================ */
'use strict';

window.PayWechat = (() => {
  const { T, money } = window.WalletCtx;

  /**
   * 调起微信支付
   *
   * @param {object}   params  平台返回的 jsapi 对象（原样透传）
   * @param {Function} onState 状态文案回调（收到「受理」「取消」时更新界面）
   */
  function invoke(params, onState) {
    const say = msg => { if (typeof onState === 'function') onState(msg); };
    const run = () => {
      if (typeof WeixinJSBridge === 'undefined') {
        App.flash('当前不在微信内，无法调起支付。请复制本页链接到微信中打开。', true);
        return;
      }
      WeixinJSBridge.invoke('getBrandWCPayRequest', params, res => {
        const msg = (res && res.err_msg) || '';
        if (msg === 'get_brand_wcpay_request:ok') {
          say('微信已受理，正在确认到账…');
          return;
        }
        if (msg === 'get_brand_wcpay_request:cancel') {
          say('已取消付款，可重新点击付款。');
          return;
        }
        App.flash('支付未完成：' + (msg || '未知原因'), true);
      });
    };
    // WeixinJSBridge 在微信里是异步注入的：早于它可用时 invoke 会失败，
    // 未就绪时挂一次 ready 事件（文档 4.6 的推荐写法）。
    if (typeof WeixinJSBridge === 'undefined') {
      document.addEventListener('WeixinJSBridgeReady', run, { once: true });
    } else {
      run();
    }
  }

  /**
   * 微信支付弹窗
   *
   * 为什么单独一个弹窗而不是复用二维码那个：这类订单 pay_url 恒为空串、
   * pay_page 也没有意义——没有可扫的码。复用会让「打开支付页」按钮指向
   * 空链接，用户点了什么都不发生。
   *
   * @param {object}   d       pay_create 的返回（含 jsapi）
   * @param {object}   p       商品行（标题回退用）
   * @param {Function} onPaid  到账/关闭后的回调
   * @param {Function} poll    ｜到账轮询（由调用方注入，避免本模块也管轮询）
   */
  function show(d, p, onPaid, poll) {
    const payFen = +(d.pay_amount || d.amount || 0);
    const close = App.modal(
      '<div class="modal" style="max-width:480px;">'
      + '<button class="modal-close" data-close>×</button>'
      + '<h3>支付 ¥' + money(payFen / 100, 2) + '</h3>'
      + '<p class="modal-sub">' + T(d.subject || (p && p.name) || '')
      + ' · 订单号 ' + T(d.out_trade_no) + '</p>'
      + '<p class="hint" style="margin:0 0 10px;">'
      + '点击下方按钮在微信中完成付款。若按钮无反应，说明当前不在微信内，'
      + '请复制本页链接到微信中打开。</p>'
      + '<div style="display:flex;gap:8px;flex-wrap:wrap;margin-bottom:10px;">'
      + '<button type="button" class="btn primary" id="pay-wechat">立即付款</button>'
      + '<button type="button" class="btn ghost" id="pay-copy">复制本页链接</button>'
      + '</div>'
      + '<p class="hint" id="pay-state" style="margin:0;">等待付款…（本页会自动检查到账，可关闭此窗口）</p>'
      + '<div class="modal-actions"><button type="button" class="btn ghost" data-close>稍后再付</button></div>'
      + '</div>');

    const copyBtn = document.getElementById('pay-copy');
    if (copyBtn) copyBtn.addEventListener('click', () => App.copyText(location.href));

    const stateEl = document.getElementById('pay-state');
    const goBtn = document.getElementById('pay-wechat');
    if (goBtn) {
      goBtn.addEventListener('click', () => invoke(d.jsapi, msg => {
        if (stateEl) stateEl.textContent = msg;
      }));
    }

    if (typeof poll === 'function') {
      poll(d.out_trade_no, stateEl, close, onPaid);
    }
  }

  return { show, invoke };
})();
