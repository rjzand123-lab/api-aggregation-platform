/* ============================================================
   用户端 · 支付方式与设备选择 · 设备判断与选择器 HTML（user-pay-options-ui.js）
   职责：按 UA 猜默认设备（含跨页记住上次选择）、设备分段控件 HTML、
         支付方式分段控件 HTML。只读 navigator/localStorage 与参数，
         不发请求、不改页面状态。
   关联：从 user-pay-options.js 拆出（原文件 211 行，200 目标线之上）。
         那边管「拉取可用支付方式 → 缓存 → 限额预检 → 绑定点击」，
         是流程与状态；这里管「默认选哪个 + 长什么样」，是纯展示层。
         被拆出的函数由 user-pay-options.js 组装进同一个 window.PayOptions，
         对外形状不变（guessDevice / deviceHTML / channelsHTML / covers …）。
   依赖：window.WalletCtx（T）
   ============================================================ */
'use strict';

window.PayOptionsUI = (() => {
  const { T } = window.WalletCtx;

  // 用户上一次的选择（跨下单保留）：同一个用户在同一个设备上连续买两次，
  // 不该让他再选一遍。存在 localStorage 而不是内存变量，是因为购买页与
  // 钱包页是两个页面，跳转后就丢了。
  const LS_KEY = 'apigw-pay-device';

  /** 按 UA 猜一个默认设备（仅作默认值，用户可改） */
  function guessDevice() {
    try {
      const saved = localStorage.getItem(LS_KEY);
      if (saved === 'pc' || saved === 'mobile') return saved;
    } catch (e) { /* 隐私模式下 localStorage 不可用，忽略 */ }
    // 触屏 + 小屏 ≈ 手机；其余按电脑处理。刻意不用「有没有 MouseEvent」
    // 这类判据：带触屏的笔记本会被判成手机。
    const touch = (navigator.maxTouchPoints || 0) > 0;
    const narrow = Math.min(window.innerWidth, window.screen ? window.screen.width : 9999) < 768;
    return touch && narrow ? 'mobile' : 'pc';
  }

  /** 记住用户的选择 */
  function rememberDevice(device) {
    try { localStorage.setItem(LS_KEY, device); } catch (e) { /* 忽略 */ }
  }

  /**
   * 设备选择器的 HTML（分段控件）
   *
   * 为什么用分段控件而不是下拉：只有两个互斥选项，且是「模式切换」语义
   * （ui-design/controls.md：2 个互斥 → 分段控件）。下拉要多一次点击，
   * 用户还看不到当前选的是哪个。
   */
  function deviceHTML(cur) {
    const one = (v, label) =>
      '<button type="button" class="pay-seg' + (cur === v ? ' is-on' : '') + '"'
      + ' data-device="' + v + '" role="radio" aria-checked="' + (cur === v) + '">'
      + T(label) + '</button>';
    return '<div class="pay-device" role="radiogroup" aria-label="付款设备">'
      + one('pc', '电脑')
      + one('mobile', '手机')
      + '</div>';
  }

  /**
   * 支付方式选择器
   *
   * @param {Array}  channels pay_channels 返回的 channels
   * @param {string} cur      当前选中的 pay_type（空 = 用默认）
   *
   * 只有一个可用方式时不渲染选择器：那种情况下「选择」没有意义，
   * 多一行控件只会让用户以为还有别的选项。
   */
  function channelsHTML(channels, cur) {
    const list = (channels || []).filter(c => c && c.pay_type);
    if (list.length <= 1) return '';
    const one = c =>
      '<button type="button" class="pay-seg' + (cur === c.pay_type ? ' is-on' : '') + '"'
      + ' data-paytype="' + T(c.pay_type) + '" role="radio" aria-checked="' + (cur === c.pay_type) + '">'
      + T(c.name || c.pay_type) + '</button>';
    return '<div class="pay-channels" role="radiogroup" aria-label="支付方式">'
      + list.map(one).join('')
      + '</div>';
  }

  return {
    guessDevice: guessDevice, rememberDevice: rememberDevice,
    deviceHTML: deviceHTML, channelsHTML: channelsHTML,
  };
})();
