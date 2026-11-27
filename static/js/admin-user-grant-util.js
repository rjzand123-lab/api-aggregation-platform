/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗共享工具
   本文件从 admin-user-grant.js 拆出，原文件超 200 行硬上限。
   职责：档位定义、数字格式化、状态徽标——弹窗表单与明细共用。
   依赖：common.js（App.esc）
   ============================================================ */
'use strict';

const AdminUserGrantUtil = (() => {
  const T = App.esc;
  // 档位定义：bit 与后端 app.GrantMaskAll 对齐（**只有 bit0-3**）
  //
  // **2026-11-27 修正：删掉重复的「最高」bit16**
  //
  // 旧表有 5 项，最后一项是 { name:'最高', bit:16, is_relay:true }，
  // 于是弹窗里出现两个「最高」——管理员分不清该勾哪个，勾错就发了一份
  // 对权限毫无作用的额度（bit16 已不再被任何判定读取）。
  //
  // 现在：反代渠道等同最高档（后端 TierEffective 把 tier=4 折成 3），
  // 勾「最高」(bit3) 就同时解锁最高档模型与反代渠道，不需要单独一位。
  //
  // bit4 已腾给「专享」，且**专享不能通过额度发放**：它由贡献者身份派生
  // （见后端 TierExclusiveBit），管理员手工发 bit4 等于凭空给人发专享。
  const TIERS = [
    { name: '初级', bit: 1 },
    { name: '中级', bit: 2 },
    { name: '高级', bit: 4 },
    { name: '最高', bit: 8 },
  ];

  /** 千分位数字（token 数量大，不加分隔符读不出量级） */
  function num(n) {
    n = +n || 0;
    if (n < 0) return '不限量';
    return n.toLocaleString('zh-CN');
  }

  /** 状态徽标：颜色区分「生效中 / 已用尽 / 已过期 / 已停用」 */
  function badge(status, name) {
    const cls = status === 'active' ? 'on'
      : status === 'exhausted' ? 'mid'
      : status === 'expired' ? 'off' : 'off';
    return `<span class="badge ${cls}">${T(name || status || '未设置')}</span>`;
  }

  return { T, TIERS, num, badge };
})();
