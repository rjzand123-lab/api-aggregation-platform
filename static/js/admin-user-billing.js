/* ============================================================
   管理后台 · 用户（users.html）· 财务弹窗总入口

   2026-11-23 需求第 3 条：**用户页与财务页合并成一页**。
   原 admin-billing-dialogs.js 挂在已删除的 billing.html 上，靠 window.BillingCtx
   传递上下文；现在直接由用户页把上下文注入进来（init），不再依赖全局变量。

   本文件原 212 行，已按弹窗职责拆分（本文件保留入口与上下文注入）：
     · admin-user-billing-util.js    共享工具（money / typeName / 有效期换算）
     · admin-user-billing-adjust.js  充值 / 赠送 / 扣减
     · admin-user-billing-logs.js    余额流水
     · admin-user-billing-quota.js   密钥消费封顶
     · admin-user-billing-convert.js 赠送额 ↔ 充值额 互转（2026-11-27）
     · admin-user-billing-audit.js   资金账本（永不清理，2026-11-27）
   对外接口保持不变：AdminUserBilling.{init, openAdjust, openConvert, openLogs,
   openQuota, money, typeName}，调用点（admin-user-settings.js / admin-users.js）
   无需改动。
   依赖：common.js（App.modal / App.flash）、api.js
   ============================================================ */
'use strict';

const AdminUserBilling = (() => {
  /** 由用户页注入的上下文：{ apiErr, reload } */
  let ctx = { apiErr: err => App.flash(err.message, true), reload: () => {} };

  const { money, typeName } = AdminUserBillingUtil;

  /** 初始化：把用户页的重载函数接进来 */
  function init(c) {
    ctx = Object.assign(ctx, c || {});
  }

  // 三个弹窗的实现已拆到独立分片；这里把当前上下文透传下去
  return {
    init,
    openAdjust: (u, preset) => AdminUserBillingAdjust.openAdjust(u, preset, ctx),
    openConvert: u => AdminUserBillingConvert.openConvert(u, ctx),
    openAudit: u => AdminUserBillingAudit.openAudit(u, ctx),
    openLogs: u => AdminUserBillingLogs.openLogs(u, ctx),
    openQuota: u => AdminUserBillingQuota.openQuota(u, ctx),
    money,
    typeName,
  };
})();
