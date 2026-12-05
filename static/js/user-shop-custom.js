/* ============================================================
   用户端 · 购买商品页 · 自定义金额充值（user-shop-custom.js）

   需求：「余额充值加一个自定义充值」——预设的 10/50/100/500 元之外，
   让用户自己填金额充值。

   后端契约（未改一行代码，走的是既有分支）：
     POST /api/user.php?route=pay_create  body { amount, subject }
       amount  = **整数分**（1 元 = 100），不接受浮点
       subject = 订单标题，默认「余额充值」
     响应同商品单：{ out_trade_no, order_no, amount, pay_amount,
                    pay_url, pay_page, can_pay, … }

   ## 为什么金额必须在这里做「元 → 分」的整数换算

   后端只收整数分（文档：金额单位是整数分，禁止浮点）。而用户输入的是
   「元」，中间那一步换算是本项目唯一可能出现「0.1+0.2≠0.3」的地方。
   因此这里**不用 parseFloat * 100**（9.9 * 100 = 989.9999999999999，
   取整后变成 989 分），而是用字符串按小数点切开，整数部分 ×100 加小数
   部分补零——与后端 paymoney.go 的 PayYuanToFen 同一套思路。

   ## 为什么上下限写死在前端也要有后端

   前端校验只是「早一步告诉用户」，不是安全边界：真正的权威校验在
   app.ValidatePayAmount（1 元 ~ 50000 元）。前端重复一遍是为了避免
   一次白跑的外部下单请求（下单会同步打支付平台）。

   依赖：window.WalletCtx（T / money / apiErr）、api.js、common.js
   ============================================================ */
'use strict';

window.UserShopCustom = (() => {
  // 只取实际用到的三个：金额格式化与统一错误提示。
  // 不取 T（HTML 转义）——本模块插入 DOM 的只有自己写死的静态文案与
  // 数字，没有任何外部字符串（金额是解析过的整数），不存在注入面。
  const { money, apiErr } = window.WalletCtx;

  // 与 app/payorder_model.go 的 payMinAmount / payMaxAmount 保持一致（单位：分）
  const MIN_FEN = 100;
  const MAX_FEN = 5000000;

  /**
   * 「元」字符串 → 整数分
   *
   * 返回 {fen} 或 {err}。刻意不接受科学计数法、千分位、负号：
   * 这些都是「用户以为自己在填金额、其实填了别的东西」的来源，
   * 与其猜，不如直接说清楚格式。
   */
  function yuanToFen(raw) {
    const s = String(raw == null ? '' : raw).trim();
    if (s === '') return { err: '请输入充值金额' };
    // 位数放宽到 9 位再交给上下限判断：若这里就限死 5 位，用户输「100000」
    // 会收到「格式不正确」——他明明输的是个合法数字，只是超了上限。
    // 报错要指向真正的原因，否则用户会反复改格式而不是改金额。
    const m = /^(\d{1,9})(?:\.(\d{1,2}))?$/.exec(s);
    if (!m) return { err: '金额格式不正确（最多两位小数）' };
    const yuan = parseInt(m[1], 10);
    const cents = m[2] ? parseInt((m[2] + '0').slice(0, 2), 10) : 0;
    const fen = yuan * 100 + cents;
    if (fen < MIN_FEN) return { err: '单笔最低 ' + money(MIN_FEN / 100, 0) + ' 元' };
    if (fen > MAX_FEN) return { err: '单笔最高 ' + money(MAX_FEN / 100, 0) + ' 元' };
    return { fen: fen };
  }

  /**
   * 余额 TAB 里的整块（TAB 不是余额时返回空串）
   *
   * 由页面主控在渲染时调用。判断「哪个 TAB 才显示」留在本模块，
   * 页面只管「余额这一栏要一块自定义充值」——将来若也想在别处出现，
   * 改这里一处即可，不必回头找页面模板。
   */
  function section(isTopup) {
    return isTopup ? cardHTML() : '';
  }

  /** 卡片 HTML */
  function cardHTML() {
    return '<div class="shop-custom" id="shop-custom">'
      + '<div class="shop-custom-text">'
      + '<div class="shop-custom-title">自定义金额</div>'
      + '<div class="shop-custom-sub">输入任意金额充进余额，余额不过期，按实际调用量扣费</div>'
      + '</div>'
      + '<div class="shop-custom-row">'
      + '<label class="shop-custom-field">'
      + '<span class="shop-custom-cur">¥</span>'
      + '<input id="shop-custom-amount" type="text" inputmode="decimal"'
      + ' autocomplete="off" placeholder="' + money(MIN_FEN / 100, 0) + ' ~ '
      + money(MAX_FEN / 100, 0) + '" aria-label="充值金额（元）">'
      + '</label>'
      // 不复用 .shop-buy：那是「整宽、margin-top:auto」的商品卡主按钮，
      // 塞进这一行会把输入框挤成一条缝。独立类名，样式在 user-shop-custom.css。
      + '<button type="button" class="shop-custom-submit" id="shop-custom-submit">去支付</button>'
      + '</div>'
      // 设备与支付方式：必须在**下单前**选，因为它们是下单参数（app_type /
      // pay_type），下单后就固定了——支付页不会再改选渠道与产品。
      + '<div class="shop-custom-opts" id="shop-custom-opts"'
      + ' data-device="' + (window.PayOptions ? window.PayOptions.guessDevice() : '') + '">'
      + '<span class="shop-custom-opt-label">付款设备</span>'
      + (window.PayOptions ? window.PayOptions.deviceHTML(window.PayOptions.guessDevice()) : '')
      + '<span class="shop-custom-opt-label" id="shop-custom-ch-label" hidden>支付方式</span>'
      + '<span id="shop-custom-channels"></span>'
      + '</div>'
      + '<p class="shop-custom-hint" id="shop-custom-hint">单笔 '
      + money(MIN_FEN / 100, 0) + ' ~ ' + money(MAX_FEN / 100, 0)
      + ' 元；付款成功后余额即时到账。</p>'
      + '</div>';
  }

  /**
   * 绑定输入与提交（每次重绘 TAB 后都要重新绑，DOM 已被替换）
   *
   * @param {Function} onPaid   到账后回调（页面主控的 load，用于刷新余额）
   */
  function bind(onPaid) {
    const box = document.getElementById('shop-custom');
    if (!box) return;
    const input = document.getElementById('shop-custom-amount');
    const btn = document.getElementById('shop-custom-submit');
    const hint = document.getElementById('shop-custom-hint');
    if (!input || !btn || !hint) return;

    // 输入时清掉上一次的错误提示：否则用户改了金额，红字还挂着，
    // 会以为自己新填的也不合法。
    input.addEventListener('input', () => {
      if (hint.dataset.err === '1') {
        hint.dataset.err = '0';
        hint.classList.remove('is-err');
        hint.textContent = '单笔 ' + money(MIN_FEN / 100, 0) + ' ~ '
          + money(MAX_FEN / 100, 0) + ' 元；付款成功后余额即时到账。';
      }
    });
    input.addEventListener('keydown', ev => {
      if (ev.key === 'Enter') { ev.preventDefault(); btn.click(); }
    });

    // 设备/支付方式选择：切换设备要重新拉一次可用支付方式（各产品的
    // 可用性与限额不同），所以 onChange 里重拉而不是只在初始化时拉一次。
    const opts = document.getElementById('shop-custom-opts');
    const chBox = document.getElementById('shop-custom-channels');
    const chLabel = document.getElementById('shop-custom-ch-label');
    if (opts && window.PayOptions) {
      window.PayOptions.bind(opts, ({ device }) => {
        if (device) window.PayOptions.loadChannels(opts, chBox, chLabel);
      });
      window.PayOptions.loadChannels(opts, chBox, chLabel);
    }

    btn.addEventListener('click', async () => {
      if (btn.disabled) return;
      const parsed = yuanToFen(input.value);
      if (parsed.err) {
        hint.dataset.err = '1';
        hint.classList.add('is-err');
        hint.textContent = parsed.err;
        input.focus();
        return;
      }
      if (!window.WalletShopPay || typeof window.WalletShopPay.show !== 'function') {
        apiErr(new Error('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试'));
        return;
      }
      // 设备与支付方式必须在**下单时**传给平台：它们决定平台用哪个产品
      // （电脑网站支付 / 手机网站支付），下单后无法更改。
      const device = opts ? opts.dataset.device : '';
      const payType = opts ? (opts.dataset.paytype || '') : '';

      // 下单前按该支付方式的真实限额预检：平台会以 50002「该支付方式不支持
      // 当前设备」或「金额超限」拒单，提前拦下能给出准确原因，也省一次
      // 白跑的外部请求（下单会同步打平台）。
      const ch = window.PayOptions ? window.PayOptions.findChannel(payType) : null;
      if (ch && window.PayOptions && !window.PayOptions.covers(ch, device, parsed.fen)) {
        hint.dataset.err = '1';
        hint.classList.add('is-err');
        hint.textContent = '该支付方式在当前设备上不支持这个金额，请换金额或换支付方式';
        return;
      }

      // 下单期间禁用：连点会建出多张订单，用户可能付两笔
      btn.disabled = true;
      btn.textContent = '下单中…';
      try {
        const d = await Api.call('/api/user.php?route=pay_create', {
          method: 'POST',
          body: {
            amount: parsed.fen,
            subject: '余额充值',
            app_type: device,
            pay_type: payType,
          },
          csrf: true,
        });
        window.WalletShopPay.show(d, { name: '余额充值' }, onPaid);
      } catch (e) {
        apiErr(e);
      } finally {
        btn.disabled = false;
        btn.textContent = '去支付';
      }
    });
  }

  return { section, cardHTML, bind, yuanToFen, MIN_FEN, MAX_FEN };
})();