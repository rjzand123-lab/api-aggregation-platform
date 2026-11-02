/* ============================================================
   管理后台 · 前台注册开关（admin/users.html）
   渲染注册开关卡片 + 最近自助注册审计（用户名/IP/时间）
   开关写入 settings 表，服务端 register 路由每次请求都校验，
   关闭后任何注册请求都无法绕过。
   ============================================================ */
'use strict';

(async () => {
  const view = document.getElementById('register-view');
  if (!view) return;
  const T = App.esc;

  async function load() {
    let d;
    try { d = await Api.call('/api/admin.php?route=register_status', {}, true); } catch (e) { return; }
    const on = !!d.enabled;
    view.innerHTML = `
      <div class="card" style="padding:18px 20px;">
        <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px;">
          <b>前台注册</b>
          <label style="display:flex;align-items:center;gap:8px;font-size:13.5px;cursor:pointer;">
            <input type="checkbox" id="reg-switch" ${on ? 'checked' : ''}> 开放注册
          </label>
        </div>
        <p style="margin:10px 0 0;font-size:12.5px;color:var(--ink-dim);line-height:1.6;">
          关闭后 <span class="mono">/api/user.php?route=register</span> 无条件返回 403，任何请求（含直连接口）都无法注册；
          用户仍只能由本页「新建用户」创建。注册审计记录自助注册的来源 IP。
        </p>
        ${d.recent && d.recent.length ? `
        <table style="margin-top:14px;">
          <tr><th>用户名</th><th>来源IP</th><th>注册时间</th></tr>
          ${d.recent.map(r => `<tr><td><b>${T(r.username)}</b></td><td class="mono">${T(r.ip)}</td><td>${T(r.created_at)}</td></tr>`).join('')}
        </table>` : '<p style="margin-top:12px;font-size:12.5px;color:var(--ink-dim);">暂无自助注册记录</p>'}
      </div>`;
    const sw = document.getElementById('reg-switch');
    sw.addEventListener('change', () => {
      Api.call('/api/admin.php?route=register_set', { method: 'POST', body: { enabled: sw.checked ? 1 : 0 }, csrf: true })
        .then(() => App.flash(sw.checked ? '已开放注册' : '已关闭注册（任何注册请求将被拒绝）'))
        .catch(() => { sw.checked = on; });
    });
  }

  load();
})();