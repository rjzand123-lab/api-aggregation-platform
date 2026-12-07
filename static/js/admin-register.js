/* ============================================================
   管理后台 · 前台注册开关（admin/users.html 底部固定区）

   2026-11-23 重构（配合第 4 条用户页布局）：
     原来本文件是「模块加载即自执行」的 IIFE，直接往 #register-view 塞内容。
     新布局里 #register-view 的 DOM 由 admin-users.js 在渲染骨架时才创建，
     自执行的时机早于骨架存在 → 脚本找不到容器直接 return，注册卡永远空白。
     现在改为暴露 AdminRegister.render()，由 admin-users.js 在骨架渲染后调用。

   职责：渲染注册开关 + 最近自助注册审计（用户名/IP/时间）。
   开关写入 settings 表，服务端 register 路由每次请求都校验，关闭后无法绕过。
   ============================================================ */
'use strict';

const AdminRegister = (() => {
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));

  async function render() {
    const view = document.getElementById('register-view');
    if (!view) return;
    let d;
    try {
      d = await Api.call('/api/admin.php?route=register_status', {}, true);
    } catch (e) {
      view.innerHTML = '<div class="alert err">读取注册配置失败：' + T(e && e.message) + '</div>';
      return;
    }
    const on = !!d.enabled;
    view.innerHTML = `
      <div class="card" style="padding:16px 18px;">
        <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px;">
          <b>前台注册</b>
          <label style="display:flex;align-items:center;gap:8px;font-size:var(--fs-1, 12px);cursor:pointer;">
            <input type="checkbox" id="reg-switch" ${on ? 'checked' : ''}> 开放注册
          </label>
        </div>
        <p style="margin:10px 0 0;font-size:var(--fs-1, 12px);color:var(--ink-dim);line-height:1.6;">
          关闭后 <span class="mono">/api/user.php?route=register</span> 无条件返回 403，任何请求（含直连接口）都无法注册；
          用户仍只能由本页「新建用户」创建。注册审计记录自助注册的来源 IP。
        </p>
        ${d.recent && d.recent.length ? `
        <div class="table-scroll table-sticky" style="margin-top:12px;max-height:240px;">
          <table>
            <thead><tr><th>用户名</th><th>来源IP</th><th>注册时间</th></tr></thead>
            <tbody>
              ${d.recent.map(r => `<tr><td><b>${T(r.username)}</b></td><td class="mono">${T(r.ip)}</td><td>${T(r.created_at)}</td></tr>`).join('')}
            </tbody>
          </table>
        </div>` : '<p style="margin-top:12px;font-size:var(--fs-1, 12px);color:var(--ink-dim);">暂无自助注册记录</p>'}
      </div>`;
    const sw = document.getElementById('reg-switch');
    if (!sw) return;
    sw.addEventListener('change', () => {
      Api.call('/api/admin.php?route=register_set', { method: 'POST', body: { enabled: sw.checked ? 1 : 0 }, csrf: true })
        .then(() => App.flash(sw.checked ? '已开放注册' : '已关闭注册（任何注册请求将被拒绝）'))
        .catch(() => { sw.checked = on; });
    });
  }

  return { render };
})();
