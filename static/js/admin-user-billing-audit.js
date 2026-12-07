/* ============================================================
   管理后台 · 用户 · 「资金账本」弹窗（balance_audit_logs）
   2026-11-27 新增。

   与「余额流水」的区别（这是本文件存在的理由）：
     余额流水（balance_logs）= 逐笔明细，含模型调用消费，一天几百条，
                              且按保留期自动清理
     资金账本（balance_audit）= 只记资金事件（签到/卡密/调整/互转），
                              行数少、永不清理，专门用来排查
                              「这笔钱哪来的」「什么时候兑换的」

   表格展示「变动前 → 变动后」的三项构成（总额/赠送/充值），
   这样任意一条记录都能独立回答「这笔之后他有多少是会过期的」。

   依赖：common.js（App.modal / App.esc）、api.js、admin-user-billing-util.js
   ============================================================ */
'use strict';

const AdminUserBillingAudit = (() => {
  const { money } = AdminUserBillingUtil;

  // 事件类型中文名（后端 type 值 → 展示文案）
  const auditTypeName = {
    checkin: '签到赠送',
    redeem: '卡密兑换',
    adjust: '管理员调整',
    convert: '额度互转',
    grant_expire: '赠送到期',
  };

  /** 金额三元组渲染：总额 / 其中赠送 / 其中充值 */
  function triple(total, granted, topup) {
    return `<b>${money(total)}</b>`
      + `<div class="muted" style="font-size:var(--fs-1, 11px);">赠 ${money(granted)} / 充 ${money(topup)}</div>`;
  }

  /** 变动额：正数加号，负数标灰 */
  function delta(amount) {
    const v = +amount || 0;
    if (v === 0) return '<span class="muted">0</span>';
    return `<span class="${v < 0 ? 'muted' : ''}">${v > 0 ? '+' : ''}${money(v)}</span>`;
  }

  /**
   * 打开资金账本
   *
   * @param {object} u   用户行（需 id / username）
   * @param {object} ctx 用户页注入的上下文 { apiErr }
   */
  async function openAudit(u, ctx) {
    let d;
    try {
      d = await Api.call('/api/admin.php?route=audit_logs&uid=' + encodeURIComponent(u.id) + '&page=1');
    } catch (e) { return ctx.apiErr(e); }

    const logs = Array.isArray(d.logs) ? d.logs : [];
    const rows = logs.map(l => `
      <tr>
        <td class="muted" style="font-size:var(--fs-1, 11px);">${App.esc(l.created_at)}</td>
        <td>${App.esc(auditTypeName[l.type] || l.type)}</td>
        <td>${delta(l.amount)}</td>
        <td>${triple(l.balance_before, l.granted_before, l.topup_before)}</td>
        <td>${triple(l.balance_after, l.granted_after, l.topup_after)}</td>
        <td class="muted" style="font-size:var(--fs-1, 11px);">${App.esc(l.expire_at || '—')}</td>
        <td class="muted">${App.esc(l.remark || '')}</td>
        <td class="muted" style="font-size:var(--fs-1, 11px);">${App.esc(l.operator || '')}</td>
      </tr>`).join('');

    const close = App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>${App.esc(u.username)} 的资金账本</h3>
        <p class="modal-sub">
          只记资金事件（签到 / 卡密 / 调整 / 互转），<b>不含模型调用消费</b>，
          且<b>永不自动清理</b>。共 ${+d.total || logs.length} 条。
        </p>
        <div class="table-scroll">
          <table>
            <thead><tr>
              <th>时间</th><th>事件</th><th>变动</th>
              <th>变动前<br><span class="muted" style="font-weight:400;font-size:var(--fs-1, 11px);">总额（赠/充）</span></th>
              <th>变动后<br><span class="muted" style="font-weight:400;font-size:var(--fs-1, 11px);">总额（赠/充）</span></th>
              <th>赠送到期</th><th>说明</th><th>操作者</th>
            </tr></thead>
            <tbody>${rows || '<tr><td colspan="8" class="empty">还没有资金事件记录</td></tr>'}</tbody>
          </table>
        </div>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>关闭</button>
        </div>
      </div>`);
    void close;
  }

  return { openAudit };
})();
