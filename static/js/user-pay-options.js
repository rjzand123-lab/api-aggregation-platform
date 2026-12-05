/* ============================================================
   用户端 · 支付方式与设备选择（user-pay-options.js）

   ## 为什么需要这个模块（2026-12-05 平台新增 app_type）

   支付宝的「电脑网站支付」与「手机网站支付」是**两个独立签约的产品**：
   电脑上用手机网站支付，收银台打不开；手机上用电脑网站支付，页面无法操作。
   两种都**不报错**，只表现为支付成功率莫名下跌。

   平台拿不到付款人的设备信息（下单是服务端到服务端调用），所以必须由
   我们的页面告诉它 —— 这就是下单参数 app_type（pc / mobile）。

   ## 为什么让用户自己选，而不是猜 UA

   UA 判断从来不可靠：手机浏览器可以开「电脑版网站」、平板两边都像、
   微信内置浏览器会改 UA。猜错的后果是收银台打不开且不报错。
   所以默认值按 UA 猜一个（省用户一次点击），但**始终显示出来让用户能改**。

   ## 依赖
   window.WalletCtx（T）、api.js、common.js
   ============================================================ */
'use strict';

window.PayOptions = (() => {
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

  /**
   * 金额是否落在某支付方式（当前设备）的可收区间内
   *
   * ## 为什么按产品而不是顶层 limits
   *
   * 文档 4.5：各产品限额独立。顶层 1~500 元、手机产品只有 1~200 元时，
   * 只看顶层会在手机上放行 300 元的单，用户付款失败。
   *
   * min/max 为 0 表示该端不限；limits 为空表示平台没给（按不限处理，
   * 不能判死——那会把「少一个字段」变成「全站付不了钱」）。
   */
  function covers(channel, device, amountFen) {
    const products = (channel && channel.products) || [];
    for (const p of products) {
      // 与后端同口径：device 为空的产品与设备无关（扫码），两种设备都能用
      if (device && p.device && p.device !== device) continue;
      const limits = p.limits || [];
      if (!limits.length) return true;
      for (const l of limits) {
        const okMin = !l.min || amountFen >= l.min;
        const okMax = !l.max || amountFen <= l.max;
        if (okMin && okMax) return true;
      }
    }
    return false;
  }

  /** 绑选择器事件（容器内所有 [data-device] / [data-paytype]） */
  function bind(root, onChange) {
    if (!root) return;
    root.querySelectorAll('[data-device]').forEach(btn => {
      btn.addEventListener('click', () => {
        const v = btn.dataset.device;
        if (root.dataset.device === v) return;
        root.dataset.device = v;
        rememberDevice(v);
        root.querySelectorAll('[data-device]').forEach(b => {
          const on = b.dataset.device === v;
          b.classList.toggle('is-on', on);
          b.setAttribute('aria-checked', String(on));
        });
        if (typeof onChange === 'function') onChange({ device: v });
      });
    });
    root.querySelectorAll('[data-paytype]').forEach(btn => {
      btn.addEventListener('click', () => {
        const v = btn.dataset.paytype;
        if (root.dataset.paytype === v) return;
        root.dataset.paytype = v;
        root.querySelectorAll('[data-paytype]').forEach(b => {
          const on = b.dataset.paytype === v;
          b.classList.toggle('is-on', on);
          b.setAttribute('aria-checked', String(on));
        });
        if (typeof onChange === 'function') onChange({ payType: v });
      });
    });
  }

  // 最近一次拉到的可用支付方式（下单前按它做限额预检）
  //
  // 模块级而不是挂 DOM：切换设备会重拉，但同一个模块实例跨 TAB 切换存活；
  // 挂 DOM 会随 innerHTML 一起丢。
  let cached = [];

  /**
   * 拉取当前设备可用的支付方式并渲染选择器
   *
   * ## 为什么每次切设备都重拉
   *
   * 各产品面向的设备不同、限额也不同（文档 4.5）。电脑上能用的支付方式
   * 与手机上不一定相同，缓存一份跨设备复用会展示出「当前设备付不了」的选项。
   *
   * ## 失败时静默隐藏选择器
   *
   * 这个接口失败只影响「能不能选支付方式」，不该让充值卡整块报错——
   * 下单仍会走后台配置的默认方式，功能不受影响。
   *
   * @param {HTMLElement} opts    容器（带 data-device / data-paytype）
   * @param {HTMLElement} chBox   支付方式按钮的挂载点
   * @param {HTMLElement} chLabel  「支付方式」标签（无选项时隐藏）
   */
  async function loadChannels(opts, chBox, chLabel) {
    if (!opts || !chBox) return;
    const device = opts.dataset.device || '';
    let list = [];
    try {
      const d = await Api.call('/api/user.php?route=pay_channels&device='
        + encodeURIComponent(device), {}, true);
      list = (d && d.channels) || [];
    } catch (e) {
      list = [];
    }
    cached = list;
    // 只有一种可用方式时不渲染选择器（channelsHTML 内部判断），但仍把
    // pay_type 记到容器上：下单时显式带上，不依赖后台默认值——
    // 后台默认值可能在用户不知情时被改过。
    if (list.length >= 1 && !opts.dataset.paytype) opts.dataset.paytype = list[0].pay_type;
    // 切设备后原先选中的方式可能在新设备上不可用，回落到第一个
    if (list.length >= 1 && !list.some(c => c.pay_type === opts.dataset.paytype)) {
      opts.dataset.paytype = list[0].pay_type;
    }
    const html = channelsHTML(list, opts.dataset.paytype);
    chBox.innerHTML = html;
    if (chLabel) chLabel.hidden = !html;
    bind(chBox, ({ payType }) => {
      if (payType) opts.dataset.paytype = payType;
    });
  }

  /** 当前缓存的可用支付方式（下单前预检用） */
  function channels() { return cached; }

  /** 按 pay_type 找缓存里的那个渠道 */
  function findChannel(payType) {
    return cached.find(c => c.pay_type === payType) || null;
  }

  return {
    guessDevice, deviceHTML, channelsHTML, covers, bind, rememberDevice,
    loadChannels, channels, findChannel,
  };
})();
