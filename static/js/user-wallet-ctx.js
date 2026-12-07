/* ============================================================
   个人中心 · 钱包页共享上下文（WalletCtx）
   ------------------------------------------------------------
   为什么单独一个文件：wallet.html 里有 5 个模块都要用 money / T / apiErr，
   而它们是**顶层 IIFE 立即解构** window.WalletCtx 的。此前 WalletCtx 定义在
   user-wallet.js 里、却排在这几个模块之后加载，于是：

     user-wallet-checkin.js  -> TypeError: Cannot destructure 'money' of undefined
     user-wallet-redeem.js   -> 同上

   两个 IIFE 当场抛错 -> window.WalletCheckin / window.WalletRedeem 从未注册
   -> user-wallet.js 里的 if (window.WalletCheckin) 静默跳过
   -> 签到卡片永远停在「加载中…」、卡密兑换卡片整块消失。

   所以本文件必须**最先加载**（在 user-wallet.js 与所有 -xxx 片段之前）。
   只放无副作用的纯工具，不依赖任何其它模块（只依赖全局 App）。
   ============================================================ */
'use strict';

window.WalletCtx = {
  /** HTML 转义 */
  T: s => App.esc(s === undefined || s === null ? '' : String(s)),
  /** 金额格式化（默认 4 位小数） */
  money: (n, d = 4) => (+n || 0).toFixed(d),
  /** 流水类型中文名 */
  typeName: {
    recharge: '充值', grant: '赠送', consume: '消费', redeem: '卡密兑换', adjust: '调整',
    convert: '额度转换', grant_expire: '赠送到期', refund: '退款',
  },
  /** 统一错误提示 */
  apiErr: e => App.flash(e.message, true),
};
