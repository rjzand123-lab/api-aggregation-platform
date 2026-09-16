/* ============================================================
   管理后台 · 用户钱包（admin/billing.html）
   充值/赠送/扣减、流水查看、密钥消费封顶
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  const money = (n, d = 4) => (+n || 0).toFixed(d);
  const typeName = { recharge: '充值', grant: '赠送', consume: '消费', redeem: '卡密兑换', adjust: '调整' };

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=users'); } catch (e) { return apiErr(e); }
    const us = d.users || [];
    const sum = us.reduce((a, u) => a + (+u.balance || 0), 0);
    view.innerHTML = `
      <div class="view-head"><h2>用户钱包</h2></div>
      <div class="stats">
        <div class="stat"><div class="num">¥${money(sum, 2)}</div><div class="label">在册余额合计</div></div>
        <div class="stat"><div class="num">${us.length}</div><div class="label">用户数</div></div>
      </div>
      <div class="card"><table>
        <tr><th>ID</th><th>用户名</th><th>余额(元)</th><th>其中赠送</th><th>赠送有效期</th><th>密钥数</th><th>状态</th><th>操作</th></tr>
        <tbody id="rows"></tbody>
      </table></div>
      <p class="hint">扣费时优先扣「赠送」，再扣充值部分；改动费率后余额实时生效，无需重新登录。</p>`;
    const tb = document.getElementById('rows');
    tb.innerHTML = us.map(u => {
      let expireText = '—';
      if (u.granted_expire_at && +u.granted_balance > 0) {
        const expireDate = new Date(u.granted_expire_at);
        const now = new Date();
        if (expireDate < now) {
          expireText = '<span style="color:#ff4d4f;">已过期</span>';
        } else {
          const daysLeft = Math.ceil((expireDate - now) / (1000 * 60 * 60 * 24));
          expireText = `${daysLeft}天后`;
        }
      }
      return `
      <tr>
        <td>${+u.id}</td>
        <td><b>${T(u.username)}</b></td>
        <td>${money(u.balance)}</td>
        <td>${money(u.granted_balance)}</td>
        <td>${expireText}</td>
        <td>${+u.key_count || 0}</td>
        <td>${+u.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td><div class="row-actions">
          <button class="btn sm primary" data-act="adjust" data-id="${u.id}">充值</button>
          <button class="btn sm ghost" data-act="logs" data-id="${u.id}">流水</button>
          <button class="btn sm ghost" data-act="quota" data-id="${u.id}">封顶</button>
        </div></td>
      </tr>`;
    }).join('');
    tb.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const u = us.find(x => +x.id === +btn.dataset.id);
      if (btn.dataset.act === 'adjust') return BillingDialogs.openAdjust(u);
      if (btn.dataset.act === 'logs') return BillingDialogs.openLogs(u);
      BillingDialogs.openQuota(u);
    }));
  }

  await load();

  window.BillingCtx = { load, T, apiErr, money, typeName, view };
})();
