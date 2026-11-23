/* ============================================================
   管理后台 · 用户（users.html）· 财务弹窗（充值调整 / 余额流水 / 密钥封顶）

   2026-11-23 需求第 3 条：**用户页与财务页合并成一页**。
   原 admin-billing-dialogs.js 挂在已删除的 billing.html 上，靠 window.BillingCtx
   传递上下文；现在直接由用户页把上下文注入进来（init），不再依赖全局变量。

   三个弹窗的职责：
     openAdjust  充值 / 赠送 / 扣减（赠送可选有效期，写入余额流水）
     openLogs    查看该用户的余额流水（最近 30 条）
     openQuota   设置单个密钥的累计消费封顶（0 = 不限）
   依赖：common.js（App.modal / App.flash）、api.js
   ============================================================ */
'use strict';

const AdminUserBilling = (() => {
  /** 由用户页注入的上下文：{ apiErr, reload } */
  let ctx = { apiErr: err => App.flash(err.message, true), reload: () => {} };

  const money = (n, d = 4) => (+n || 0).toFixed(d);
  const typeName = { recharge: '充值', grant: '赠送', consume: '消费', redeem: '卡密兑换', adjust: '调整' };

  /** 初始化：把用户页的重载函数接进来 */
  function init(c) {
    ctx = Object.assign(ctx, c || {});
  }

  /** 充值 / 赠送 / 扣减 */
  function openAdjust(u) {
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>调整余额 · ${App.esc(u.username)}</h3>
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
            <input type="date" name="expire_date" id="expire-date-input" style="display:none;margin-top:8px;">
          </div>
          <label>备注（写入流水）</label>
          <input type="text" name="remark" placeholder="如 9 月预付款">
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确认</button>
          </div>
        </form>
      </div>`);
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
          // 自定义日期 → 天数：按日历日算，今天选今天 = 0 天（不过期）
          const selectedDate = new Date(f.expire_date.value + 'T23:59:59');
          const diffMs = selectedDate.getTime() - Date.now();
          expireDays = Math.max(0, Math.ceil(diffMs / (1000 * 60 * 60 * 24)));
        } else if (preset !== '0') {
          expireDays = parseInt(preset, 10) || 0;
        }
      }
      try {
        const r = await Api.request('/api/admin.php?route=balance_adjust', {
          method: 'POST', csrf: true,
          body: {
            uid: +u.id, action: f.action.value, amount: +f.amount.value,
            remark: f.remark.value.trim(), expire_days: expireDays,
          },
        });
        close();
        App.flash('已调整，' + f.action.value + ' ' + money(r.changed) + ' 元，现余额 ¥' + money(r.balance));
        ctx.reload();
      } catch (e) { ctx.apiErr(e); }
    });
  }

  /** 余额流水 */
  async function openLogs(u) {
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

  /** 密钥消费封顶 */
  async function openQuota(u) {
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

  return { init, openAdjust, openLogs, openQuota, money, typeName };
})();
