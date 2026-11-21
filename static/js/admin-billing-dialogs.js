/* 用户钱包 · 弹窗操作（充值调整、流水查看、密钥封顶） */
'use strict';
{
  const money = (n, d = 4) => (+n || 0).toFixed(d);

  function openAdjust(u) {
    const { T, apiErr, view } = window.BillingCtx;
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>调整余额 · ${T(u.username)}</h3>
        <p class="modal-sub">当前余额 ¥${money(u.balance)}（其中赠送 ¥${money(u.granted_balance)}）</p>
        <form id="adj-form">
          <label>操作</label>
          <select name="action">
            <option value="recharge">充值（计入充值余额）</option>
            <option value="grant">赠送（计入赠送余额）</option>
            <option value="reduce">扣减（优先扣赠送）</option>
          </select>
          <label>金额（元）</label>
          <input type="number" name="amount" step="any" min="0.000001" required placeholder="如 50 或 0.1">
          <div id="expire-section" style="display:none;">
            <label>赠送有效期</label>
            <select name="expire_preset">
              <option value="0">永久有效</option>
              <option value="7">7天</option>
              <option value="30">30天</option>
              <option value="90">90天</option>
              <option value="180">180天</option>
              <option value="365">365天</option>
              <option value="custom">自定义...</option>
            </select>
            <input type="date" name="expire_date" id="expire-date-input" style="display:none;margin-top:8px;" placeholder="选择过期日期">
          </div>
          <label>备注（写入流水）</label>
          <input type="text" name="remark" placeholder="如 9 月预付款">
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确认</button>
          </div>
        </form>`);
    const actionSelect = document.querySelector('#adj-form select[name="action"]');
    const expireSection = document.getElementById('expire-section');
    const expirePreset = document.querySelector('#adj-form select[name="expire_preset"]');
    const expireDateInput = document.getElementById('expire-date-input');
    actionSelect.addEventListener('change', () => {
      expireSection.style.display = actionSelect.value === 'grant' ? 'block' : 'none';
    });
    expirePreset.addEventListener('change', () => {
      expireDateInput.style.display = expirePreset.value === 'custom' ? 'block' : 'none';
    });
    document.getElementById('adj-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      let expireDays = 0;
      if (f.action.value === 'grant') {
        const preset = f.expire_preset.value;
        if (preset === 'custom' && f.expire_date.value) {
          const selectedDate = new Date(f.expire_date.value);
          const now = new Date();
          const diffMs = selectedDate.getTime() - now.getTime();
          expireDays = Math.ceil(diffMs / (1000 * 60 * 60 * 24));
          if (expireDays < 0) expireDays = 0;
        } else if (preset !== '0') {
          expireDays = parseInt(preset);
        }
      }
      try {
        const r = await Api.request('/api/admin.php?route=balance_adjust', {
          method: 'POST', csrf: true,
          body: { uid: +u.id, action: f.action.value, amount: +f.amount.value, remark: f.remark.value.trim(), expire_days: expireDays },
        });
        close();
        App.flash('已调整，' + f.action.value + ' ' + money(r.changed) + ' 元，现余额 ¥' + money(r.balance));
        window.BillingCtx.load();
      } catch (e) { apiErr(e); }
    });
  }

  async function openLogs(u) {
    const { T, apiErr, typeName: tn } = window.BillingCtx;
    let d;
    try { d = await Api.call('/api/admin.php?route=balance_logs&uid=' + u.id); } catch (e) { return apiErr(e); }
    const rows = (d.logs || []).map(l => `
      <tr>
        <td>${T(l.created_at)}</td>
        <td>${T(tn[l.type] || l.type)}</td>
        <td class="${l.amount < 0 ? 'muted' : ''}">${l.amount < 0 ? '' : '+'}${money(l.amount)}</td>
        <td>${money(l.balance_after)}</td>
        <td>${T(l.model || '—')}</td>
        <td>${T(l.key_name || '—')}</td>
        <td class="muted">${T(l.remark || '')}</td>
      </tr>`).join('');
    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>${T(u.username)} 的余额流水</h3>
        <p class="modal-sub">共 ${d.total} 条，显示最近 ${Math.min(d.logs.length, 30)} 条</p>
        <table>
          <tr><th>时间</th><th>类型</th><th>变动</th><th>变动后</th><th>模型</th><th>密钥</th><th>备注</th></tr>
          <tbody>${rows || '<tr><td colspan="7" class="empty">还没有流水</td></tr>'}</tbody>
        </table>
        <div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div>
      </div>`);
  }

  async function openQuota(u) {
    const { T, apiErr } = window.BillingCtx;
    let d;
    try { d = await Api.call('/api/admin.php?route=key_quotas&uid=' + u.id); } catch (e) { return apiErr(e); }
    const keys = d.keys || [];
    App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>密钥消费封顶 · ${T(u.username)}</h3>
        <p class="modal-sub">封顶作用于单个密钥的累计消费，0 表示不限；钱仍从本人余额扣。</p>
        <table>
          <tr><th>密钥</th><th>已消费</th><th>封顶(元)</th><th></th></tr>
          <tbody>${keys.map(k => `
            <tr>
              <td>${T(k.name)}</td>
              <td>${money(k.quota_used)}</td>
              <td><input type="number" step="0.01" min="0" class="q-in" data-id="${k.id}" value="${k.quota_limit}"></td>
              <td><button class="btn sm ghost q-save" data-id="${k.id}">保存</button></td>
            </tr>`).join('') || '<tr><td colspan="4" class="empty">该用户还没有密钥</td></tr>'}</tbody>
        </table>
        <div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div>
      </div>`);
    document.querySelectorAll('.q-save').forEach(btn => btn.addEventListener('click', async () => {
      const input = document.querySelector('.q-in[data-id="' + btn.dataset.id + '"]');
      try {
        await Api.request('/api/admin.php?route=key_quota_set', {
          method: 'POST', csrf: true, body: { key_id: +btn.dataset.id, quota_limit: +input.value },
        });
        App.flash('已更新封顶');
      } catch (e) { apiErr(e); }
    }));
  }

  window.BillingDialogs = { openAdjust, openLogs, openQuota };
}
