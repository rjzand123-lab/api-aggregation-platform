/* ============================================================
   管理后台 · 反代账号「还要等多久」的倒计时文案（单一来源）
   ------------------------------------------------------------
   为什么需要它：账号积分用完时，管理员真正想知道的不是「已用完」这三个字，
   而是「什么时候能再用」。后端把恢复秒数算好下发（credit_seconds），
   前端只负责把秒数变成人话，避免两处各写一套格式导致口径漂移。

   口径与弹窗第 5 节「高级选项」的设置一致：
     · 开了自动签到 → 到下次签到时刻（签到给额度）
     · 否则         → 到「额度刷新整点」（默认 0 点）

   量级分档（与徽标 suffix 同一套规则）：
     < 1 分钟 → 「即将恢复」
     < 1 小时 → 「约 N 分钟后恢复」
     < 1 天   → 「约 H小时M分后恢复」
     >= 1 天  → 「约 D天H小时后恢复」
   依赖：无（纯函数）。使用方：admin-relay-accounts-render.js。
   ============================================================ */
'use strict';

const RelayRecoverText = (() => {

  /**
   * 秒数 → 人话
   * @param {number} sec 恢复剩余秒数（<=0 或非法值返回空串，表示不适用）
   * @returns {string} 如「约 3小时20分后恢复」
   */
  function humanize(sec) {
    const n = Math.floor(Number(sec) || 0);
    if (!(n > 0)) return '';
    if (n < 60) return '即将恢复';
    if (n < 3600) return '约 ' + Math.floor(n / 60) + ' 分钟后恢复';
    if (n < 86400) {
      const h = Math.floor(n / 3600);
      const m = Math.floor((n % 3600) / 60);
      return '约 ' + h + '小时' + (m ? m + '分' : '') + '后恢复';
    }
    const d = Math.floor(n / 86400);
    const h = Math.floor((n % 86400) / 3600);
    return '约 ' + d + '天' + (h ? h + '小时' : '') + '后恢复';
  }

  /**
   * 「已用完」徽标 + 倒计时（列表页账号块用）
   *
   * 为什么放这里而不是渲染层：徽标文案与倒计时必须同源——两处各拼一次
   * 迟早出现「徽标说 3 小时、旁边文字说 2 小时」的矛盾。
   *
   * @param {object} a accounts[] 里的一项（读 credit_seconds）
   * @returns {string} HTML 片段；无倒计时信息时只给徽标
   */
  function usedUpHtml(a) {
    // 转义用 common.js 的 App.esc（2026-12-07 重复代码自查：此处原是第 12 份
    // 手写转义表，转义表与 App.esc 完全一致；使用方 yqapi/sources.html 已加载 common.js）
    const esc = App.esc;
    const rt = humanize((a || {}).credit_seconds);
    const title = '积分已用完，恢复前不会参与转发' + (rt ? '；' + rt : '');
    return ' <span class="badge err sm" title="' + esc(title) + '">已用完</span>'
      + (rt ? '<span class="muted"> · ' + esc(rt) + '</span>' : '');
  }

  return { humanize, usedUpHtml };
})();
