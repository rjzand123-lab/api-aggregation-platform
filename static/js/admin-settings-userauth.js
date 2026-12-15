/* 管理后台 · 系统设置 / 本地用户系统卡片：模式切换、远程地址、发信配置、API 密钥管理 */
'use strict';

const AdminSettingsUserAuth = (() => {
  const T = App.esc;

  function card(d) {
    const isRemote = d && d.mode === 'remote';
    return `<div class="card">
      <h3>用户系统</h3>
      <p class="modal-sub">
        登录 / 注册 / 找回密码等用户系统接口（/api/v1/auth/* 与 /api/v1/apps/self.php）的实现方式。
        本地模式使用本站用户表；远程模式把请求原样转发到认证平台，远程修好后切换即可。
      </p>
      <div class="ff" style="margin-bottom:10px;">
        <select id="ua-mode" style="width:100%;">
          <option value="local" ${isRemote ? '' : 'selected'}>本地实现</option>
          <option value="remote" ${isRemote ? 'selected' : ''}>远程认证平台</option>
        </select>
        <label>运行模式</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="text" id="ua-remote-url" value="${T(d && d.remote_url || '')}" placeholder=" ">
        <label>远程认证平台地址（仅远程模式使用）</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="password" id="ua-remote-key" value="" autocomplete="off" placeholder=" ">
        <label>远程 API Key（${d && d.remote_key_set ? '已设置，留空保持不变' : '未设置'}）</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="text" id="ua-mail-url" value="${T(d && d.mail_api_url || '')}" placeholder=" ">
        <label>发信接口地址</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="password" id="ua-mail-key" value="" autocomplete="off" placeholder=" ">
        <label>发信接口密钥（${d && d.mail_key_set ? '已设置，留空保持不变' : '未设置'}）</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="text" id="ua-mail-from" value="${T(d && d.mail_from || '')}" placeholder=" ">
        <label>发件人邮箱（可选）</label>
      </div>
      <button class="btn primary" id="ua-save">保存用户系统配置</button>

      <div style="margin-top:18px;border-top:1px solid var(--border,#eee);padding-top:14px;">
        <b>应用 API 密钥</b>
        <p class="modal-sub">外部程序调用用户系统接口时使用的密钥（pk_ 开头），secret 只在生成时显示一次。</p>
        <div id="ua-keys" class="table-scroll" style="margin-bottom:10px;"></div>
        <button class="btn" id="ua-key-create">生成新密钥</button>
        <div id="ua-key-result" style="margin-top:10px;"></div>
      </div>
    </div>`;
  }

  function keysHtml(keys) {
    if (!keys || !keys.length) return '<p style="font-size:var(--fs-1,11px);color:var(--ink-dim);">暂无密钥</p>';
    return '<table><thead><tr><th>前缀</th><th>状态</th><th>最近使用</th><th>创建时间</th><th></th></tr></thead><tbody>' +
      keys.map(k => `<tr>
        <td class="mono">${T(k.prefix)}</td>
        <td>${k.status === 1 ? '启用' : '已停用'}</td>
        <td>${T(k.last_used_at || '-')}</td>
        <td>${T(k.created_at || '')}</td>
        <td>
          <button class="btn" data-ua-rotate="${k.id}">轮换</button>
          <button class="btn" data-ua-revoke="${k.id}">吊销</button>
        </td>
      </tr>`).join('') + '</tbody></table>';
  }

  async function refreshKeys(view) {
    const box = view.querySelector('#ua-keys');
    if (!box) return;
    try {
      const d = await Api.call('/api/admin?route=user_auth_keys', {}, true);
      box.innerHTML = keysHtml(d && d.keys);
      box.querySelectorAll('[data-ua-rotate]').forEach(btn => btn.addEventListener('click', async () => {
        try {
          const r = await Api.call('/api/admin?route=user_auth_key_rotate', {
            method: 'POST', body: { key_id: +btn.dataset.uaRotate }, csrf: true,
          });
          showKeyResult(view, r);
          refreshKeys(view);
        } catch (e) { App.flash(e.message || '轮换失败', true); }
      }));
      box.querySelectorAll('[data-ua-revoke]').forEach(btn => btn.addEventListener('click', async () => {
        try {
          await Api.call('/api/admin?route=user_auth_key_revoke', {
            method: 'POST', body: { key_id: +btn.dataset.uaRevoke }, csrf: true,
          });
          App.flash('密钥已吊销');
          refreshKeys(view);
        } catch (e) { App.flash(e.message || '吊销失败', true); }
      }));
    } catch (e) { box.innerHTML = '<div class="alert err">' + T(e.message || '读取失败') + '</div>'; }
  }

  function showKeyResult(view, r) {
    const box = view.querySelector('#ua-key-result');
    if (!box || !r) return;
    box.innerHTML = '<div class="alert ok">新密钥（只显示这一次，请立即保存）：<br>' +
      '<code>' + T(r.prefix || '') + '.' + T(r.secret || '') + '</code></div>';
  }

  async function mount(view) {
    const save = view.querySelector('#ua-save');
    if (!save) return;
    const btn = view.querySelector('#ua-key-create');
    if (btn) btn.addEventListener('click', async () => {
      try {
        const r = await Api.call('/api/admin?route=user_auth_key_create', { method: 'POST', body: {}, csrf: true });
        showKeyResult(view, r);
        refreshKeys(view);
      } catch (e) { App.flash(e.message || '生成失败', true); }
    });
    save.addEventListener('click', async () => {
      const body = {
        mode: view.querySelector('#ua-mode').value,
        remote_url: view.querySelector('#ua-remote-url').value.trim(),
        mail_api_url: view.querySelector('#ua-mail-url').value.trim(),
        mail_from: view.querySelector('#ua-mail-from').value.trim(),
      };
      const rk = view.querySelector('#ua-remote-key').value.trim();
      const mk = view.querySelector('#ua-mail-key').value.trim();
      if (rk) body.remote_key = rk;
      if (mk) body.mail_api_key = mk;
      try {
        await Api.call('/api/admin?route=user_auth_set', { method: 'POST', body, csrf: true });
        App.flash('用户系统配置已保存');
      } catch (e) { App.flash(e.message || '保存失败', true); }
    });
    await refreshKeys(view);
  }

  return { card, mount };
})();
