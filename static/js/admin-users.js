/* ============================================================
   管理后台 · 用户（admin/users.html）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  const fmt = n => (n || 0).toLocaleString();

  async function loadUsers() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=users'); } catch (e) { return apiErr(e); }
    view.innerHTML = `
      <div class="view-head">
        <h2>用户列表</h2>
        <button class="btn primary" id="user-add">＋ 新建用户</button>
      </div>
      <div class="card">
        <table>
          <tr><th>ID</th><th>用户名</th><th>等级</th><th>密钥数</th><th>接入源</th><th>反代</th><th>状态</th><th>操作</th></tr>
          <tbody id="user-rows"></tbody>
        </table>
      </div>`;
    const tbody = document.getElementById('user-rows');
    tbody.innerHTML = d.users.map(u => `
      <tr>
        <td>${+u.id}</td>
        <td><b>${T(u.username)}</b></td>
        <td>
          <select class="level-sel" data-id="${u.id}" style="width:auto;padding:6px 10px;">
            <option value="0" ${+u.level === 0 ? 'selected' : ''}>普通（免费密钥）</option>
            <option value="1" ${+u.level === 1 ? 'selected' : ''}>中等（免费+中等）</option>
            <option value="2" ${+u.level === 2 ? 'selected' : ''}>最高（全部密钥）</option>
          </select>
        </td>
        <td>${fmt(u.key_n)}</td>
        <td>${+u.source_n ? '<button class="btn sm ghost" data-act="sources" data-id="' + u.id + '">' + fmt(u.source_n) + ' 个源</button>' : '<span class="muted">—</span>'}</td>
        <td>${u.relay_enabled ? '<span class="badge on" title="该用户可创建「反代」类型密钥">已开</span>' : '<span class="badge off" title="默认关闭：反代渠道仅对授权用户开放">关</span>'}</td>
        <td>${+u.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="sources" data-id="${u.id}">${+u.source_n ? '查看API源' : '接入源'}</button>
          <button class="btn sm ghost" data-act="relay" data-id="${u.id}" title="控制该用户能否创建反代类型密钥">${u.relay_enabled ? '关反代' : '开反代'}</button>
          <button class="btn sm ghost" data-act="toggle" data-id="${u.id}">${+u.enabled ? '停用' : '启用'}</button>
          <button class="btn sm ghost" data-act="reset" data-id="${u.id}">重置密码</button>
        </div></td>
      </tr>`).join('');
    tbody.querySelectorAll('.level-sel').forEach(sel => sel.addEventListener('change', () => {
      Api.call('/api/admin.php?route=user_set_level', { method: 'POST', body: { id: sel.dataset.id, level: +sel.value }, csrf: true })
        .then(() => App.flash('已更新等级')).catch(apiErr);
    }));
    tbody.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = btn.dataset.id;
      if (act === 'sources') { openUserSources(id); return; }
      if (act === 'toggle') {
        Api.call('/api/admin.php?route=user_toggle', { method: 'POST', body: { id }, csrf: true })
          .then(() => { App.flash('已切换'); loadUsers(); }).catch(apiErr);
      } else if (act === 'relay') {
        // 反代权限开关：开启后该用户的建密钥表单才出现「反代」类型
        Api.call('/api/admin.php?route=user_relay_toggle', { method: 'POST', body: { id }, csrf: true })
          .then(() => { App.flash('已切换反代权限'); loadUsers(); }).catch(apiErr);
      } else {
        const close = App.modal(`
          <div class="modal" style="max-width:380px;">
            <button class="modal-close" data-close>×</button>
            <h3>重置密码</h3>
            <form id="rp-form">
              <label>新密码（8-72位，须含字母和数字）</label>
              <input type="password" name="password" required>
              <div class="modal-actions">
                <button type="button" class="btn ghost" data-close>取消</button>
                <button type="submit" class="btn primary">重置</button>
              </div>
            </form>
          </div>`);
        document.getElementById('rp-form').addEventListener('submit', async e => {
          e.preventDefault();
          try {
            await Api.call('/api/admin.php?route=user_reset_pass', { method: 'POST', body: { id, password: e.target.password.value }, csrf: true });
            close(); App.flash('密码已重置');
          } catch (err) { apiErr(err); }
        });
      }
    }));
    document.getElementById('user-add').addEventListener('click', () => {
      const close = App.modal(`
        <div class="modal" style="max-width:420px;">
          <button class="modal-close" data-close>×</button>
          <h3>新建用户</h3>
          <form id="user-form">
            <label>用户名（3-50位字母数字下划线）</label>
            <input type="text" name="username" required>
            <label>密码（8-72位，须含字母和数字）</label>
            <input type="password" name="password" required>
            <label>等级</label>
            <select name="level">
              <option value="0">普通（只能建免费密钥）</option>
              <option value="1">中等（免费+中等）</option>
              <option value="2">最高（全部密钥）</option>
            </select>
            <div class="modal-actions">
              <button type="button" class="btn ghost" data-close>取消</button>
              <button type="submit" class="btn primary">创建</button>
            </div>
          </form>
        </div>`);
      document.getElementById('user-form').addEventListener('submit', async e => {
        e.preventDefault();
        const f = e.target;
        try {
          await Api.call('/api/admin.php?route=user_create', { method: 'POST', body: { username: f.username.value.trim(), password: f.password.value, level: +f.level.value }, csrf: true });
          close(); App.flash('已创建'); loadUsers();
        } catch (err) { apiErr(err); }
      });
    });
  }

  // 查看某用户接入的 API 源：只展示接口配置（名称/URL/分类/模型/密钥备注），绝不暴露上游密钥明文
  async function openUserSources(uid) {
    let d;
    try { d = await Api.call('/api/admin.php?route=user_sources&user_id=' + uid); } catch (e) { return apiErr(e); }
    const srcs = d.sources || [];
    if (!srcs.length) { App.flash('该用户未接入任何 API 源'); return; }
    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>用户接入的 API 源（${srcs.length} 个）</h3>
        <p class="modal-sub">上游密钥仅展示备注名，明文不可见</p>
        <table>
          <tr><th>名称</th><th>分类</th><th>上游URL</th><th>密钥备注</th><th>模型</th><th>状态</th></tr>
          ${srcs.map(s => {
            const models = (() => { try { return JSON.parse(s.models || '[]'); } catch (e) { return []; } })();
            const vis = App.arr(s.vision_models).length;
            const keyNotes = (s.keys || []).map(k => (k.enabled ? '<span class="badge on">启用</span> ' : '<span class="badge off">停用</span> ') + T(k.note || '未命名')).join('<br>') || '<span class="muted">—</span>';
            return `
            <tr>
              <td><b>${T(s.name)}</b></td>
              <td>${T((App.TIERS || ['', '免费', '中等', '高级'])[+s.tier] ?? +s.tier)}</td>
              <td class="mono muted" style="max-width:220px;word-break:break-all;">${T(s.base_url)}</td>
              <td>${keyNotes}</td>
              <td class="mono" style="font-size:11.5px;">${T(models.slice(0, 5).join(', '))}${models.length > 5 ? '…' : ''}${vis ? ' <span class="badge sm mid">🖼 ' + vis + '</span>' : ''}</td>
              <td>${+s.status ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
            </tr>`;
          }).join('')}
        </table>
      </div>`);
  }

  loadUsers();
})();