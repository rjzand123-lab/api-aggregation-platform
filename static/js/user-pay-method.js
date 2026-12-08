/* ============================================================
   用户端 · 支付方式选择弹窗（user-pay-method.js）

   ## 背景（2026-12-05）

   聚合平台那边只剩支付宝了，而支付宝分两种支付产品：

     电脑网站支付（pc）  → 展示二维码，用手机扫码付
     手机网站支付（mobile）→ 拉起支付宝 App 直接付

   平台靠下单参数 app_type 决定用哪个。**选错不报错**，只表现为收银台
   打不开或二维码扫不了——所以必须让用户自己选，且要说清区别。

   ## 为什么做成下单前的弹窗

   app_type 是**下单参数**，下单后就固定了（平台那张单已经按某个产品
   建好）。所以「选方式」必须在建单之前，不能等建完单再改。

   ## 为什么两个都列出来，而不是按 UA 自动选

   用户可能用手机浏览器打开电脑版页面（想扫码让另一台设备付），
   也可能在电脑上想用手机 App 付。UA 判断从来不可靠，猜错的后果是
   用户点了没反应且不知道为什么。列出来让他点，一次点击换确定性。

   依赖：window.WalletCtx（T）、common.js（App.modal）
   ============================================================ */
'use strict';

window.PayMethod = (() => {
  const { T } = window.WalletCtx;

  const LS_KEY = 'apigw-pay-device';

  /** 上次选的方式（作为默认高亮，省一次判断） */
  function remembered() {
    try {
      const v = localStorage.getItem(LS_KEY);
      if (v === 'pc' || v === 'mobile') return v;
    } catch (e) { /* 隐私模式不可用，忽略 */ }
    return '';
  }

  function remember(v) {
    try { localStorage.setItem(LS_KEY, v); } catch (e) { /* 忽略 */ }
  }

  /** 按 UA 猜一个（仅当用户从没选过时用作默认高亮） */
  function guess() {
    const saved = remembered();
    if (saved) return saved;
    const touch = (navigator.maxTouchPoints || 0) > 0;
    const narrow = Math.min(window.innerWidth, window.screen ? window.screen.width : 9999) < 768;
    return touch && narrow ? 'mobile' : 'pc';
  }

  // 两种方式的说明文案。
  //
  // 为什么写「扫码」与「拉起 App」而不是「电脑 / 手机」：用户关心的是
  // **接下来会发生什么**，不是平台内部的设备分类。说「电脑支付」时用
  // 手机访问的人会以为自己选错了。
  const OPTIONS = [
    {
      value: 'pc',
      title: '扫码支付',
      desc: '页面显示二维码，用手机支付宝扫一扫完成付款',
      icon: 'qr',
    },
    {
      value: 'mobile',
      title: '手机支付',
      desc: '直接拉起支付宝 App 付款（需在手机上打开本页）',
      icon: 'phone',
    },
  ];

  // 商品名末尾的「尾巴价格」（后台常把名字填成「初级包·9.8元」）。
  // 只认 `¥数字` 与 `数字元` 两种结尾；写成「结尾有数字就砍」会把
  // 「·10 次」「·V2」这类名字砍残。
  const TRAILING_PRICE = /[\s·・|,，\-—_]*([¥￥]\s*\d+(?:\.\d+)?|\d+(?:\.\d+)?\s*元)$/;

  /**
   * 弹窗顶部「买什么 + 多少钱」：名字与价格**各说一次**。
   *
   * 原来直接拼 `名字 · ¥金额`，名字自带价格时就成了
   * 「初级包·9.8元 · ¥9.80」——同一价格两遍、格式还不一致，像算错了。
   * 现在去掉名字里的价格尾巴，金额只由 amountFen（价格真源）给出；
   * 不从名字里抠数字——名字是可改的文本，金额不是。
   *
   * @returns {{name: string, price: string}} 净名与格式化价格（无金额时 price 为空）
   */
  function briefSubject(subject, amountFen) {
    const raw = String(subject === undefined || subject === null ? '' : subject).trim();
    const name = raw.replace(TRAILING_PRICE, '').trim();
    const fen = Math.round(+amountFen || 0);
    return {
      // 名字整个就是价格时（极端命名）保留原文，免得顶部只剩一个金额
      name: name || raw,
      price: fen > 0 ? '¥' + (fen / 100).toFixed(2) : '',
    };
  }

  /** 一个选项的 HTML */
  function optionHTML(o, cur) {
    return '<button type="button" class="pm-opt' + (cur === o.value ? ' is-on' : '')
      + (o.disabled ? ' is-off' : '') + '"'
      + ' data-method="' + o.value + '" role="radio" aria-checked="' + (cur === o.value) + '"'
      + (o.disabled ? ' disabled aria-disabled="true"' : '') + '>'
      + '<span class="pm-opt-icon" aria-hidden="true">' + iconSVG(o.icon) + '</span>'
      + '<span class="pm-opt-text">'
      + '<span class="pm-opt-title">' + T(o.title) + '</span>'
      + '<span class="pm-opt-desc">' + T(o.desc) + '</span>'
      + '</span>'
      + '<span class="pm-opt-check" aria-hidden="true"></span>'
      + '</button>';
  }

  /** 内联 SVG 图标（禁止外部 CDN，见 file-organization 规则） */
  function iconSVG(kind) {
    if (kind === 'wallet') {
      return '<svg viewBox="0 0 24 24" width="22" height="22" fill="none"'
        + ' stroke="currentColor" stroke-width="1.8" stroke-linecap="round"'
        + ' stroke-linejoin="round"><rect x="3" y="6" width="18" height="13" rx="2.5"/>'
        + '<path d="M3 10h18"/><circle cx="16.5" cy="14.5" r="1.2"/></svg>';
    }
    if (kind === 'phone') {
      return '<svg viewBox="0 0 24 24" width="22" height="22" fill="none"'
        + ' stroke="currentColor" stroke-width="1.8" stroke-linecap="round"'
        + ' stroke-linejoin="round"><rect x="6" y="2" width="12" height="20" rx="2.5"/>'
        + '<line x1="10.5" y1="18.5" x2="13.5" y2="18.5"/></svg>';
    }
    return '<svg viewBox="0 0 24 24" width="22" height="22" fill="none"'
      + ' stroke="currentColor" stroke-width="1.8" stroke-linecap="round"'
      + ' stroke-linejoin="round"><rect x="3" y="3" width="7" height="7" rx="1"/>'
      + '<rect x="14" y="3" width="7" height="7" rx="1"/>'
      + '<rect x="3" y="14" width="7" height="7" rx="1"/>'
      + '<path d="M14 14h3v3h-3zM20 14v3M14 20h3M20 20h1"/></svg>';
  }

  /** 底部那句提示：说清「点下去之后会发生什么」，两种方式完全不同 */
  function hintText(method) {
    return method === 'balance'
      ? '选好后会立即从充值余额扣款，额度当场到账，不经过支付宝。'
      : '选好后会立即创建订单并跳转支付宝。';
  }

  /**
   * 弹出支付方式选择
   *
   * @param {object}   opts { subject, amountFen }  仅用于标题展示
   * @param {Function} done (method) => void  用户选定后回调（method = pc|mobile）
   *
   * 用户关掉弹窗时不回调 —— 调用方据此知道「他没选」。
   */
  function choose(opts, done) {
    const o = opts || {};
    // 用充值余额支付（2026-12-08）：只有「买额度包」这类按额度折算的商品才有，
    // 由调用方显式传 allowBalance。续付订单、余额充值都不该出现这个选项——
    // 用余额买余额是「左口袋进右口袋」，续付的金额早已定死。
    //
    // 放在选项列表**最前面**：它是唯一「点一下就完事」的方式，其余两个都要
    // 跳到支付宝。不够钱时仍然显示（置灰 + 写明差多少），因为「差多少、
    // 去哪儿补」本身就是用户最需要的信息，藏起来他只会以为没有这个功能。
    const bal = o.allowBalance && window.ShopBalancePay
      ? window.ShopBalancePay.methodOption(o.amountFen)
      : null;
    const list = bal ? [bal].concat(OPTIONS) : OPTIONS;
    // 默认仍然高亮用户上次用的方式（在线支付），**不**默认选中余额。
    //
    // 余额一旦点下去就是当场扣钱、不可逆。把它设成默认选中，用户不看就点
    // 「去支付」，扣完才发现没走支付宝——这类投诉无法用「你自己没看清」解释。
    // 选项排在第一位、写明「立即到账」，已经足够被发现。
    const cur = guess();
    let picked = cur;

    const body = '<div class="modal pm-modal" style="max-width:420px;">'
      + '<button class="modal-close" data-close>×</button>'
      + '<h3>选择支付方式</h3>'
      // 顶部一行：商品名（去重价格后）+ 只出现一次的金额，金额加粗作视觉锚点。
      // 用 span 而不是把金额塞进名字：两者语义不同（是什么 / 多少钱），
      // 窄屏换行时也不会把「¥9.80」拆成两截。
      + (function () {
        const sub = briefSubject(o.subject, o.amountFen);
        if (!sub.name && !sub.price) return '';
        return '<p class="pm-subject">'
          + (sub.name ? '<span class="pm-subject-name">' + T(sub.name) + '</span>' : '')
          + (sub.price ? '<span class="pm-subject-price">' + sub.price + '</span>' : '')
          + '</p>';
      })()
      + '<div class="pm-list" role="radiogroup" aria-label="支付方式">'
      + list.map(x => optionHTML(x, cur)).join('')
      + '</div>'
      // 余额不足时给一个去处：用户此刻最需要的不是「不行」，而是「去哪儿补」。
      // 做成列表下方的一行链接而不是塞进选项里——选项是 disabled 的按钮，
      // 按钮内的链接点不动（disabled 会吞掉点击）。
      + (bal && bal.disabled
        ? '<p class="pm-topup"><a href="/user/wallet.html">去充值 →</a>'
          + '<span class="pm-topup-note">充值余额可用于购买，赠送余额不能</span></p>'
        : '')
      + (window.PayRefundNote ? window.PayRefundNote.html() : '') // 退款说明，见该模块
      + '<p class="hint pm-hint" id="pm-hint" style="margin:10px 0 0;">'
      + hintText(picked) + '</p>'
      + '<div class="modal-actions">'
      + '<button type="button" class="btn ghost" data-close>取消</button>'
      + '<button type="button" class="btn primary" id="pm-go">去支付</button>'
      + '</div>'
      + '</div>';

    const close = App.modal(body);
    const root = document.querySelector('.pm-modal');
    if (!root) return;

    // 点选项只改高亮与 picked，不立即提交：
    // 误触一个选项就跳走会让用户莫名付款，多一次「去支付」确认更安全
    root.querySelectorAll('[data-method]').forEach(btn => {
      btn.addEventListener('click', () => {
        if (btn.disabled) return; // 余额不足的选项点不动，也不该改变选中态
        picked = btn.dataset.method;
        root.querySelectorAll('[data-method]').forEach(b => {
          const on = b.dataset.method === picked;
          b.classList.toggle('is-on', on);
          b.setAttribute('aria-checked', String(on));
        });
        const hint = root.querySelector('#pm-hint');
        if (hint) hint.textContent = hintText(picked);
      });
    });

    // 「查看完整规则」的绑定交给独立模块（它自己知道怎么降级）
    if (window.PayRefundNote) window.PayRefundNote.bind(root);
    const go = root.querySelector('#pm-go');
    if (go) {
      go.addEventListener('click', () => {
        remember(picked);
        if (typeof close === 'function') close();
        if (typeof done === 'function') done(picked);
      });
    }
  }

  return { choose, guess, OPTIONS, briefSubject };
})();