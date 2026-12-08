/* ============================================================
   用户端 · 用充值余额直接买额度包（user-shop-balance-pay.js）

   职责：回答三件事——
     ① 这个用户现在有多少「充值余额」（钱包页那一栏，不含赠送额）
     ② 支付方式弹窗里那个「用充值余额支付」选项长什么样、够不够钱
     ③ 用户选了它之后怎么下单（幂等键、请求、结果提示）

   ## 为什么单独一个文件

   user-pay-method.js 只管「选哪种方式」，user-shop-pay-create.js 只管
   「拿定方式后建单」。余额支付与这两件事都不一样：它没有收银台、
   没有二维码、当场扣钱当场到货，失败文案也完全不同（差多少钱）。
   塞进那两个文件里，两边都会同时承担「在线支付」与「余额支付」两套语义。

   ## 为什么只认「充值余额」

   需求原话：「用户可以直接使用充值余额去购买额度包，记住是充值余额」。
   赠送余额是平台白送的，不能拿来买包——所以判据是 topped_up
   （= 总余额 − 赠送余额），不是 balance。用 balance 会让赠送额变相
   能买包，与需求相反。

   依赖：api.js（Api）、common.js（App）、user-wallet-ctx.js（WalletCtx）
   ============================================================ */
'use strict';

window.ShopBalancePay = (() => {
  /** 当前用户的充值余额（元）。0 = 未知/没有，两种情况都按「不够」处理 */
  let topup = 0;

  /**
   * 记录钱包快照（购买页每次加载都会调）
   *
   * @param {object} w route=wallet 的响应（含 balance / granted / topped_up）
   */
  function setWallet(w) {
    const v = w && typeof w.topped_up !== 'undefined' ? +w.topped_up : 0;
    topup = v > 0 ? v : 0;
  }

  /** 当前充值余额（元） */
  function topupYuan() { return topup; }

  /**
   * 支付方式弹窗里的「用充值余额支付」选项
   *
   * @param {number} amountFen 这一单要付多少（分）
   * @returns {object|null} null = 这一单不该出现余额选项
   */
  function methodOption(amountFen) {
    const fen = Math.round(+amountFen || 0);
    if (fen <= 0) return null; // 没有金额就没有「够不够」可言（如续付订单）
    const have = Math.round(topup * 100);
    const enough = have >= fen;
    const short = Math.max(0, fen - have);
    return {
      value: 'balance',
      title: '用充值余额支付',
      desc: enough
        ? '当前充值余额 ¥' + (have / 100).toFixed(2) + '，立即到账，不用扫码'
        : '充值余额不足，还差 ¥' + (short / 100).toFixed(2) + '；赠送余额不能用于购买',
      icon: 'wallet',
      disabled: !enough,
    };
  }

  /**
   * 生成幂等键
   *
   * 为什么必须是随机串而不是「商品 id + 时间」：重复提交的裁决靠唯一索引，
   * 而唯一索引需要两次提交算出**同一个**值。所以键要在「用户点下这一次」
   * 时生成一次，然后在整个重试过程中复用——本函数每次调用都生成新值，
   * 调用方必须只调一次并把结果带到底。
   */
  function newIdem() {
    const bytes = new Uint8Array(12);
    if (window.crypto && window.crypto.getRandomValues) {
      window.crypto.getRandomValues(bytes);
    } else {
      for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    }
    let s = '';
    for (let i = 0; i < bytes.length; i++) s += bytes[i].toString(16).padStart(2, '0');
    return 'b' + s; // 前缀固定字母：服务端只接受字母数字与 - _
  }

  /**
   * 发起一次余额购买
   *
   * @param {object}   p      { productId } 或 { tier, tokens, amount, version }
   * @param {string}   name   商品名（成功提示用）
   * @param {Function} onDone 成功后的刷新回调（页面重新拉余额与商品）
   * @returns {Promise<boolean>} 是否买成功
   */
  async function pay(p, name, onDone) {
    const body = { idem: newIdem() };
    if (p && p.productId) {
      body.product_id = p.productId;
    } else if (p && p.tier) {
      body.custom_tier = p.tier;
      if (p.version) body.custom_version = p.version;
      if (p.tokens > 0) body.tokens = p.tokens;
      else body.amount = p.amount;
    } else {
      App.flash('订单参数缺失，请刷新页面后重试', true);
      return false;
    }
    try {
      const d = await Api.call('/api/user.php?route=pay_balance', {
        method: 'POST', body: body, csrf: true,
      });
      // 扣款成功后才更新本地余额：失败时不能把数字改小，否则用户会以为
      // 「钱扣了但没买成」，而实际一分没动。
      if (d && typeof d.balance !== 'undefined') {
        setWallet({ topped_up: d.topup_balance, balance: d.balance });
      }
      App.flash((name ? name + ' 已到账' : '购买成功') + '，额度已生效');
      if (typeof onDone === 'function') onDone();
      return true;
    } catch (e) {
      App.flash((e && e.message) || '余额支付失败，请稍后重试', true);
      return false;
    }
  }

  return { setWallet, topupYuan, methodOption, newIdem, pay };
})();
