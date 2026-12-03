/* ============================================================
   个人中心 · 购买商品 — 支付弹窗与到账轮询（user-wallet-shop-pay.js）

   为什么从 user-wallet-shop.js 拆出：那边已经 213 行，超 200 目标线。
   拆的依据是职责边界清晰——本文件只做「下单成功之后」的事：
   展示支付链接、复制、轮询到账、到账后通知调用方刷新。
   它不关心商品长什么样、也不决定买什么。

   关于二维码（重要）：项目里**没有任何 QR 实现**（grep qrcode / 二维码
   只命中注释）。不引第三方库、不用外部 CDN 是硬约束，而手写一个符合
   ISO/IEC 18004 的编码器（多版本 × 多纠错级别 + 掩码评估）要几百行，
   出错时用户扫不出来却看不出原因，风险与收益不成比例。
   因此这里把 pay_url 当**链接**处理：可点击跳转 + 一键复制，
   手机端复制到支付 App、桌面端直接点开都能完成付款。

   后端：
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
    const url = String(d.pay_url || '');
    const close = App.modal(
      '<div class="modal" style="max-width:480px;">'
      + '<button class="modal-close" data-close>×</button>'
      + '<h3>支付 ¥' + money((+d.amount || 0) / 100, 2) + '</h3>'
      + '<p class="modal-sub">' + T(d.subject || (p && p.name) || '') + ' · 订单号 ' + T(d.out_trade_no) + '</p>'
      + '<p class="hint" style="margin:0 0 10px;">'
      + '点击下方链接前往支付页完成付款（手机端也可复制链接后粘贴到支付 App）。'
      + '本站不生成二维码图片：二维码内容串就是这条支付链接，任何设备都能直接打开。</p>'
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
