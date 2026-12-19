/* ============================================================
   管理后台 · 用户 · 财务弹窗共享工具
   本文件从 admin-user-billing.js 拆出，原文件超 200 行硬上限。
   职责：金额格式化、流水类型中文名、赠送有效期天数换算——三个财务
         弹窗（调整余额 / 余额流水 / 密钥封顶）共用的纯函数。
   依赖：无
   ============================================================ */
'use strict';

const AdminUserBillingUtil = (() => {
  const money = (n, d = 4) => (+n || 0).toFixed(d);

  /** 充值余额：后端分列字段（可为负） */
  function topupOf(u) { return +u.topped_up_balance || 0; }
  const typeName = { recharge: '充值', grant: '赠送', consume: '消费', redeem: '卡密兑换', adjust: '调整', convert: '额度转换' };

  /**
   * 赠送有效期 → 天数
   * @param form 调整余额弹窗的表单元素（读 expire_preset / expire_date）
   * @returns {number} 天数，0 = 不过期
   */
  function expireDaysOf(form) {
    if (form.action.value !== 'grant') return 0;
    const preset = form.expire_preset.value;
    if (preset === 'custom' && form.expire_date.value) {
      // 自定义日期 → 天数：按日历日算，今天选今天 = 0 天（不过期）
      const selectedDate = new Date(form.expire_date.value + 'T23:59:59');
      const diffMs = selectedDate.getTime() - Date.now();
      return Math.max(0, Math.ceil(diffMs / (1000 * 60 * 60 * 24)));
    }
    if (preset === '0') return 0;
    return parseInt(preset, 10) || 0;
  }

  return { money, typeName, expireDaysOf, topupOf };
})();
