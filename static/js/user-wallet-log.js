/* ============================================================
   个人中心 · 钱包 · 余额流水行渲染（纯函数，user/wallet.html）
   职责：单条流水行的 HTML（全部明细表 + 当天明细弹窗共用），以及
         「本次动的是赠送还是充值」的标注（grant_part → 赠送/充值/拆分）。
         只有字符串拼接，不发请求、不碰页面状态。
   关联：从 user-wallet.js 拆出（原文件 218 行，200 目标线之上）。
         这些是「流水怎么显示」的格式化逻辑，与钱包主控的
         「取数 → 装配卡片 → 分页」是两件事，且本文件被
         user-wallet-dialogs.js 跨页复用，单独成文件才能说清依赖方向。
         工具函数来自 user-wallet-ctx.js（本文件须在其后加载）；
         渲染结果挂到 window.WalletCtx.logRow，弹窗与主控都从那里取。
   ============================================================ */
'use strict';

(() => {
  const { T, money, typeName } = window.WalletCtx;

  /* 单条流水行（全部明细表 + 当天明细弹窗共用）；shortTime 时只显示时分秒 */
  function logRow(l, shortTime) {
    const t = shortTime ? String(l.created_at).slice(11, 19) : String(l.created_at);
    return `<tr>
    <td>${T(t)}</td>
    <td>${T(typeName[l.type] || l.type)}</td>
    <td class="${l.amount < 0 ? 'muted' : ''}">${l.amount < 0 ? '' : '+'}${money(l.amount)}</td>
    <td>${money(l.balance_after)}</td>
    <td>${T(l.model || '—')}</td>
    <td class="muted">${l.prompt_tokens}/${l.completion_tokens}/${l.cached_tokens}</td>
    <td class="muted">${T(l.remark || '')}${partTag(l)}</td>
  </tr>`;
  }
  window.WalletCtx.logRow = logRow;

  /**
   * 「本次动的是赠送还是充值」标注（2026-11-27 新增）
   *
   * 为什么需要：流水原本只显示总变动额，用户看到 -0.62 不知道扣的是哪部分钱，
   * 遇到「赠送快到期」的困惑时无法自查。后端 balance_logs.grant_part 已记了
   * 本次涉及的赠送金额，这里据此渲染：
   *   - grant_part 与 amount 同额 → 全额动的是赠送
   *   - grant_part 为 0         → 全额动的是充值
   *   - 介于两者之间            → 先扣赠送、不足再扣充值（拆分显示）
   * 转换流水（type=convert，amount=0）不适用本规则，直接跳过。
   */
  function partTag(l) {
    const amt = Math.abs(+l.amount || 0);
    const gp = Math.abs(+l.grant_part || 0);
    if (amt <= 0 || l.type === 'convert') return '';
    let txt;
    if (gp >= amt - 1e-9) txt = '赠送';
    else if (gp <= 1e-9) txt = '充值';
    else txt = `赠送 ${money(gp, 4)} + 充值 ${money(amt - gp, 4)}`;
    return ` <span class="muted" style="font-size:var(--fs-1, 11px);">（${T(txt)}）</span>`;
  }
})();
