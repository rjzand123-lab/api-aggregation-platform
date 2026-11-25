/* ============================================================
   管理后台 · 用户 · 「密钥消费封顶」弹窗
   本文件从 admin-user-billing.js 拆出，原文件超 200 行硬上限。
   职责：列出该用户所有密钥的累计消费与封顶值，逐行保存（0 = 不限）。
   依赖：common.js（App.modal / App.esc / App.flash）、api.js、
         admin-user-billing-util.js（money）
   ============================================================ */
'use strict';

const AdminUserBillingQuota = (() => {
  const { money } = AdminUserBillingUtil;

  /** 密钥消费封顶 */
  async function openQuota(u, ctx) {
    let d;
    try {
      d = await Api.call('/api/admin.php?route=key_quotas&uid=' + encodeURIComponent(u.id));
    } catch (e) { return ctx.apiErr(e); }
    const keys = d.keys || [];
    App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>密钥消费封顶 · ${App.esc(u.username)}</h3>
        <p class="modal-sub">封顶作用于单个密钥的累计消费，0 表示不限；钱仍从本人余额扣。</p>
        <div class="table-scroll">
          <table>
            <thead><tr><th>密钥</th><th>已消费</th><th>封顶(元)</th><th></th></tr></thead>
            <tbody>${keys.map(k => `
              <tr>
                <td>${App.esc(k.name)}</td>
                <td>${money(k.quota_used)}</td>
                <td><input type="number" step="0.01" min="0" class="q-in" data-id="${+k.id}" value="${+k.quota_limit || 0}"></td>
                <td><button class="btn sm ghost q-save" data-id="${+k.id}">保存</button></td>
              </tr>`).join('') || '<tr><td colspan="4" class="empty">该用户还没有密钥</td></tr>'}</tbody>
          </table>
        </div>
        <div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div>
      </div>`);
    document.querySelectorAll('.q-save').forEach(btn => btn.addEventListener('click', async () => {
      const input = document.querySelector('.q-in[data-id="' + btn.dataset.id + '"]');
      try {
        await Api.request('/api/admin.php?route=key_quota_set', {
          method: 'POST', csrf: true, body: { id: +btn.dataset.id, quota_limit: +input.value },
        });
        App.flash('已更新封顶');
      } catch (e) { ctx.apiErr(e); }
    }));
  }

  return { openQuota };
})();
