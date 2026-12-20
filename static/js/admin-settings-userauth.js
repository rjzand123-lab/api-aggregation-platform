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
        本地实现用本站用户表并由下方发信接口发验证码；远程认证平台把请求原样转发过去，邮件由平台自己发。
      </p>
      <div class="ua-tabs" role="tablist" aria-label="用户系统实现方式">
        <button type="button" class="ua-tab${isRemote ? '' : ' is-on'}" data-ua-mode="local" role="tab"
          id="ua-tab-local" aria-controls="ua-panel-local" aria-selected="${isRemote ? 'false' : 'true'}">本地实现</button>
        <button type="button" class="ua-tab${isRemote ? ' is-on' : ''}" data-ua-mode="remote" role="tab"
          id="ua-tab-remote" aria-controls="ua-panel-remote" aria-selected="${isRemote ? 'true' : 'false'}">远程认证平台</button>
      </div>
      <div class="ua-panel" id="ua-panel-local" role="tabpanel" aria-labelledby="ua-tab-local"${isRemote ? ' hidden' : ''}>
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
      </div>
      <div class="ua-panel" id="ua-panel-remote" role="tabpanel" aria-labelledby="ua-tab-remote"${isRemote ? '' : ' hidden'}>
        <div class="ff" style="margin-bottom:10px;">
          <input type="text" id="ua-remote-url" value="${T(d && d.remote_url || '')}" placeholder=" ">
          <label>远程认证平台地址</label>
        </div>
        <div class="ff" style="margin-bottom:10px;">
          <input type="password" id="ua-remote-key" value="" autocomplete="off" placeholder=" ">
          <label>远程 API Key（完整 key：prefix.secret；${d && d.remote_key_set ? '已设置，留空保持不变' : '未设置'}）</label>
        </div>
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

  async function refreshKeys(root) {
    const box = root.querySelector('#ua-keys');
    if (!box) return;
    try {
      const d = await Api.call('/api/admin?route=user_auth_keys', {}, true);
      box.innerHTML = keysHtml(d && d.keys);
      box.querySelectorAll('[data-ua-rotate]').forEach(btn => btn.addEventListener('click', async () => {
        try {
          const r = await Api.call('/api/admin?route=user_auth_key_rotate', {
            method: 'POST', body: { key_id: +btn.dataset.uaRotate }, csrf: true,
          });
          showKeyResult(root, r);
          refreshKeys(root);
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

  function showKeyResult(root, r) {
    const box = root.querySelector('#ua-key-result');
    if (!box || !r) return;
    box.innerHTML = '<div class="alert ok">新密钥（只显示这一次，请立即保存）：<br>' +
      '<code>' + T(r.prefix || '') + '.' + T(r.secret || '') + '</code></div>';
  }

  async function mount(view) {
    const save = view.querySelector('#ua-save');
    if (!save) return;
    // 取值一律以卡片自身为根：打开分组弹窗时卡片被搬进弹窗，不再位于 view 之下，
    // 用 view 查字段只会拿到 null，保存时直接抛错（接口因此返回 500）。
    const root = save.closest('.card') || view;
    // 当前选中的实现方式记在卡片上，保存时按它提交，不依赖下拉框节点
    root.dataset.uaMode = root.querySelector('.ua-tab.is-on')
      ? root.querySelector('.ua-tab.is-on').getAttribute('data-ua-mode') : 'local';
    const tabs = Array.from(root.querySelectorAll('.ua-tab'));
    function activateTab(id) {
      root.dataset.uaMode = id;
      tabs.forEach(b => {
        const on = b.getAttribute('data-ua-mode') === id;
        b.classList.toggle('is-on', on);
        b.setAttribute('aria-selected', on ? 'true' : 'false');
      });
      const panels = { local: root.querySelector('#ua-panel-local'), remote: root.querySelector('#ua-panel-remote') };
      Object.keys(panels).forEach(k => { if (panels[k]) panels[k].hidden = k !== id; });
    }
    tabs.forEach((btn, i) => {
      btn.addEventListener('click', () => activateTab(btn.getAttribute('data-ua-mode')));
      btn.addEventListener('keydown', ev => {
        if (ev.key !== 'ArrowRight' && ev.key !== 'ArrowLeft') return;
        ev.preventDefault();
        const next = tabs[(i + (ev.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length];
        activateTab(next.getAttribute('data-ua-mode'));
        next.focus();
      });
    });
    const btn = root.querySelector('#ua-key-create');
    if (btn) btn.addEventListener('click', async () => {
      try {
        const r = await Api.call('/api/admin?route=user_auth_key_create', { method: 'POST', body: {}, csrf: true });
        showKeyResult(root, r);
        refreshKeys(root);
      } catch (e) { App.flash(e.message || '生成失败', true); }
    });

    async function saveConfig() {
      const remoteUrl = root.querySelector('#ua-remote-url');
      const mailUrl = root.querySelector('#ua-mail-url');
      const mailFrom = root.querySelector('#ua-mail-from');
      if (!remoteUrl || !mailUrl || !mailFrom) {
        throw new Error('配置项没加载完整，请刷新页面重试');
      }
      const body = {
        mode: root.dataset.uaMode === 'remote' ? 'remote' : 'local',
        remote_url: remoteUrl.value.trim(),
        mail_api_url: mailUrl.value.trim(),
        mail_from: mailFrom.value.trim(),
      };
      const remoteKey = root.querySelector('#ua-remote-key');
      const mailKey = root.querySelector('#ua-mail-key');
      const rk = remoteKey ? remoteKey.value.trim() : '';
      const mk = mailKey ? mailKey.value.trim() : '';
      if (rk) body.remote_key = rk;
      if (mk) body.mail_api_key = mk;
      await Api.call('/api/admin?route=user_auth_set', { method: 'POST', body, csrf: true });
      App.flash('用户系统配置已保存');
    }

    save.addEventListener('click', async () => {
      try { await saveConfig(); } catch (e) { App.flash(e.message || '保存失败', true); }
    });
    // 弹窗底部「保存本组全部」此前漏接这张卡，点了底部按钮对用户系统配置无反应
    AdminSettingsLayout.wireSave(root, saveConfig);
    await refreshKeys(root);
  }

  return { card, mount };
})();
