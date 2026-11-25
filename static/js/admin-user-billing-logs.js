/* ============================================================
   管理后台 · 用户 · 「余额流水」弹窗
   本文件从 admin-user-billing.js 拆出，原文件超 200 行硬上限。
   职责：拉取某用户最近 30 条余额流水并渲染成表格。
   依赖：common.js（App.modal / App.esc）、api.js、admin-user-billing-util.js
   ============================================================ */
'use strict';

const AdminUserBillingLogs = (() => {
  const { money, typeName } = AdminUserBillingUtil;

  /** 余额流水 */
  async function openLogs(u, ctx) {
    let d;
    try {
      d = await Api.call('/api/admin.php?route=balance_logs&uid=' + encodeURIComponent(u.id));
    } catch (e) { return ctx.apiErr(e); }
    const logs = Array.isArray(d.logs) ? d.logs : [];
    const rows = logs.map(l => `
      <tr>
        <td>${App.esc(l.created_at)}</td>
        <td>${App.esc(typeName[l.type] || l.type)}</td>
        <td class="${l.amount < 0 ? 'muted' : ''}">${l.amount < 0 ? '' : '+'}${money(l.amount)}</td>
        <td>${money(l.balance_after)}</td>
        <td>${App.esc(l.model || '—')}</td>
        <td>${App.esc(l.key_name || '—')}</td>
        <td class="muted">${App.esc(l.remark || '')}</td>
      </tr>`).join('');
    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>${App.esc(u.username)} 的余额流水</h3>
        <p class="modal-sub">共 ${+d.total || logs.length} 条，显示最近 ${logs.length} 条</p>
        <div class="table-scroll">
          <table>
            <thead><tr><th>时间</th><th>类型</th><th>变动</th><th>变动后</th><th>模型</th><th>密钥</th><th>备注</th></tr></thead>
            <tbody>${rows || '<tr><td colspan="7" class="empty">还没有流水</td></tr>'}</tbody>
          </table>
        </div>
        <div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div>
      </div>`);
  }

  return { openLogs };
})();
