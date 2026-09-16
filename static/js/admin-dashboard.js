/* ============================================================
   管理后台 · 概览（admin/dashboard.html）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  let d;
  try { d = await Api.call('/api/admin.php?route=dashboard'); } catch (e) { return AdminCommon.apiErr(e); }
  const t = d.tokens;
  view.innerHTML = `
    <div class="stats">
      <div class="stat"><div class="num">${d.sources}</div><div class="label">API源总数（启用 ${d.sources_on}）</div></div>
      <div class="stat"><div class="num">${d.users}</div><div class="label">用户</div></div>
      <div class="stat"><div class="num">${d.keys}</div><div class="label">客户端密钥</div></div>
      <div class="stat"><div class="num">${d.today_ok}</div><div class="label">今日成功</div></div>
      <div class="stat"><div class="num" style="color:#e0685f">${d.today_fail}</div><div class="label">今日失败</div></div>
      <div class="stat"><div class="num">${d.total_ok}</div><div class="label">累计成功</div></div>
    </div>
    <div class="stats" style="margin-top:14px;">
      <div class="stat"><div class="num">${t.total.toLocaleString()}</div><div class="label">总 Token（输入+输出）</div></div>
    </div>
    <div class="card" style="margin-top:20px;">
      <h2>今日各源请求</h2>
      <table>
        <tr><th>API源</th><th>成功</th><th>失败</th></tr>
        ${d.sources_today.length ? d.sources_today.map(s => `
          <tr><td><b>${T(s.name)}</b></td><td><span class="badge ok">${+s.ok_n}</span></td><td><span class="badge err">${+s.fail_n}</span></td></tr>
        `).join('') : '<tr><td colspan="3" class="empty">今天还没有请求记录</td></tr>'}
      </table>
    </div>
  `;
})();
