/* ============================================================
   API聚合网站 · 反代凭据行「积分文案」
   ------------------------------------------------------------
   本文件从 source-modal-account-info.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：本文件只放「积分数字 → 人话」的纯函数，
   不碰 DOM 事件、不发请求。

   职责：
     creditText()   行内一行紧凑文案（剩余 / 总额）
     creditTitle()  悬停提示里的套餐明细（不占版面）
     num()          数字收敛（3901.850000 → 3901.85）
     readCredit()   读出后端下发的积分 JSON 缓存
     defaultCreditRoute() 按协议推导积分路由
   依赖：无（纯函数）；由 sync / fetch 模块调用。
   ============================================================ */
'use strict';

const SourceAccountInfoCredit = (() => {
  /** 数字收敛：3901.850000 → 3901.85，整数不带 .00 */
  function num(v) {
    const n = Number(v);
    return Number.isFinite(n) ? String(Math.round(n * 100) / 100) : String(v);
  }

  /** 一行的积分文案；未保存的行返回空串（隐藏），已保存但无缓存显示「积分 —」 */
  function creditText(row) {
    const c = row.__credit;
    const saved = (row.dataset.accountKey || '') !== '';
    if (!c) return saved ? '积分 —' : '';
    if (c.error) return '积分获取失败';
    if (c.remain === null || c.remain === undefined || c.remain === '') return saved ? '积分 —' : '';
    let t = '剩余 ' + num(c.remain);
    if (c.total !== null && c.total !== undefined && c.total !== '') t += ' / 总额 ' + num(c.total);
    return t;
  }

  /** 积分悬停提示：把套餐明细放在 title，行内只留一行紧凑文案 */
  function creditTitle(row) {
    const c = row.__credit;
    if (!c) return '';
    if (c.error) return String(c.error);
    const pkgs = Array.isArray(c.packages) ? c.packages : [];
    if (!pkgs.length) return '';
    return pkgs.map(p => {
      const bits = [String(p.name || '套餐')];
      bits.push('剩 ' + num(p.remain) + (p.capacity ? ' / 共 ' + num(p.capacity) : ''));
      if (p.end_time) bits.push('到期 ' + p.end_time);
      return bits.join('：');
    }).join('\n');
  }

  /** 极简转义：套餐名来自上游，不能直接当 HTML 插入 */
  function escHtml(s) {
    return String(s).replace(/[&<>"']/g, ch => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    })[ch]);
  }

  /** 读出行上后端下发的积分 JSON（无则 null） */
  function readCredit(row) {
    const el = row.querySelector('[data-credit]');
    const raw = el ? (el.dataset.creditJson || '') : '';
    if (!raw) { row.__credit = null; return; }
    try { row.__credit = JSON.parse(raw); } catch (e) { row.__credit = null; }
  }

  /**
   * 按协议推导积分路由（与 source-modal-account-bulk.js 的 SUPPORTED 同口径）
   *
   * 服务端 relay_credits_refresh 内部按协议分发，所以支持账号视图的协议
   * 统一走这一条；不支持的协议返回空串（按钮隐藏 + 点击给明确提示）。
   */
  function defaultCreditRoute(proto) {
    const SUPPORTED = ['trae', 'workbuddy', 'qoder'];
    return SUPPORTED.indexOf(String(proto || '').trim()) !== -1 ? 'relay_credits_refresh' : '';
  }

  return { num, creditText, creditTitle, escHtml, readCredit, defaultCreditRoute };
})();
