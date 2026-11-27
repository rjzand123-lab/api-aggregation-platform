/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗共享工具
   本文件从 admin-user-grant.js 拆出，原文件超 200 行硬上限。
   职责：档位定义、数字格式化、状态徽标——弹窗表单与明细共用。
   依赖：common.js（App.esc）
   ============================================================ */
'use strict';

const AdminUserGrantUtil = (() => {
  const T = App.esc;
  // 档位定义：bit 与后端 app.GrantMaskAll 对齐（bit0-3 四档 + bit4 反代）
  // 文案与后端 app.TierName 一致：0初级 1中级 2高级 3最高 4最高(反代渠道，等同最高)
  // 2026-11-27：源档位只有 0-3 四档，反代渠道在权限与倍率上等同最高。
  const TIERS = [
    { name: '初级', bit: 1 },
    { name: '中级', bit: 2 },
    { name: '高级', bit: 4 },
    { name: '最高', bit: 8 },
    { name: '最高', bit: 16, is_relay: true },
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
