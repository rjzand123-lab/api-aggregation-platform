/* ============================================================
   管理后台 · 客户端密钥（admin/keys.html）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { keyTypeBadge, apiErr } = AdminCommon;
  const fmt = n => (n || 0).toLocaleString();

  async function loadKeys() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=keys'); } catch (e) { return apiErr(e); }
    const users = await Api.call('/api/admin.php?route=users').catch(() => ({ users: [] }));
    view.innerHTML = `
      <div class="view-head">
        <h2>客户端密钥</h2>
        <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;">
          <span class="muted" id="key-sel-count">已选 0 项</span>
          <button class="btn sm ghost" id="key-batch-disable" disabled>批量作废</button>
          <button class="btn sm danger" id="key-batch-delete" disabled>批量删除</button>
          <button class="btn primary" id="key-add">＋ 新建密钥</button>
        </div>
      </div>
      <div class="card">
        <table>
          <tr><th style="width:32px"><input type="checkbox" id="key-check-all" title="全选"></th><th>备注</th><th>密钥</th><th>类型</th><th>所属用户</th><th>DS优化</th><th>复读熔断</th><th>用途</th><th>日限额</th><th>累计</th><th>状态</th><th>操作</th></tr>
          <tbody id="key-rows"></tbody>
        </table>
      </div>`;
    const tbody = document.getElementById('key-rows');
    tbody.innerHTML = d.keys.map(k => `
      <tr>
        <td><input type="checkbox" class="key-check" data-id="${k.id}"></td>
        <td><b>${T(k.name)}</b></td>
        <td><span class="muted">••••（已隐藏，创建时展示一次）</span></td>
        <td>${keyTypeBadge(k.key_type === null || k.key_type === undefined ? null : +k.key_type)}</td>
        <td>${k.user_id !== null && k.user_id !== undefined ? T(k.owner_name || '-') : '<span class="badge on">超级密钥</span>'}</td>
        <td>${+k.ds_opt ? '<span class="badge on" title="网关自动为 DeepSeek 模型注入 thinking+temperature=0.1">开</span>' : '<span class="badge off" title="默认关闭">关</span>'}</td>
        <td>${+k.rep_detect ? '<span class="badge on" title="检测到模型复读死循环时强制截断输出">开</span>' : '<span class="badge off" title="默认关闭，原样透传">关</span>'}</td>
        <td>${k.prefer === 'coding' ? '<span class="badge on" title="模型列表按编程参考分从高到低排序">编程</span>' : '<span class="badge off" title="模型列表按免费优先→速度快排序">聊天</span>'}</td>
        <td>${+k.daily_limit > 0 ? fmt(k.daily_limit) + ' 次/日' : '不限'}</td>
        <td>${fmt(k.request_count)}</td>
        <td>${+k.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="toggle" data-id="${k.id}">${+k.enabled ? '封禁' : '启用'}</button>
          <button class="btn sm ghost" data-act="ds_toggle" data-id="${k.id}">${+k.ds_opt ? '关DS优化' : '开DS优化'}</button>
          <button class="btn sm ghost" data-act="rep_toggle" data-id="${k.id}">${+k.rep_detect ? '关熔断' : '开熔断'}</button>
          <button class="btn sm ghost" data-act="prefer_toggle" data-id="${k.id}" title="切换模型列表排序：聊天/编程倾向">${k.prefer === 'coding' ? '改聊天' : '改编程'}</button>
          ${k.user_id !== null && k.user_id !== undefined ? '<button class="btn sm ghost" data-act="type" data-id="' + k.id + '">改类型</button>' : ''}
          <button class="btn sm danger" data-act="delete" data-id="${k.id}">删除</button>
        </div></td>
      </tr>`).join('');
    tbody.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = btn.dataset.id;
      if (act === 'type') { openTypeModal(+id); return; }
      const go = () => Api.call('/api/admin.php?route=key_' + act, { method: 'POST', body: { id }, csrf: true })
        .then(() => { App.flash(act === 'ds_toggle' ? '已切换 DS 优化' : act === 'rep_toggle' ? '已切换复读熔断' : '已操作'); loadKeys(); }).catch(apiErr);
      act === 'delete' ? App.confirmDialog('确认删除该密钥？', go) : go();
    }));
    document.getElementById('key-add').addEventListener('click', () => openKeyModal(users.users || []));

    // ---- 批量选择与批量操作（作废=停用 / 删除） ----
    const countSel = () => document.querySelectorAll('.key-check:checked').length;
    const updBatch = () => {
      const n = countSel();
      const all = document.querySelectorAll('.key-check');
      document.getElementById('key-sel-count').textContent = '已选 ' + n + ' 项';
      document.getElementById('key-batch-disable').disabled = n === 0;
      document.getElementById('key-batch-delete').disabled = n === 0;
      const ca = document.getElementById('key-check-all');
      if (ca) ca.checked = all.length > 0 && n === all.length;
    };
    document.getElementById('key-check-all').addEventListener('change', e => {
      document.querySelectorAll('.key-check').forEach(c => { c.checked = e.target.checked; });
      updBatch();
    });
    tbody.addEventListener('change', e => { if (e.target.classList.contains('key-check')) updBatch(); });
    const batchAct = (action, label, tip) => {
      const ids = Array.from(document.querySelectorAll('.key-check:checked')).map(c => +c.dataset.id);
      if (!ids.length) return;
      const go = () => Api.call('/api/admin.php?route=key_batch', { method: 'POST', body: { action, ids }, csrf: true })
        .then(() => { App.flash(label + '成功（' + ids.length + ' 项）'); loadKeys(); }).catch(apiErr);
      App.confirmDialog(tip, go);
    };
    document.getElementById('key-batch-disable').addEventListener('click', () =>
      batchAct('disable', '已作废', '确认作废选中的密钥？（停用后客户端立即失效，可重新启用）'));
    document.getElementById('key-batch-delete').addEventListener('click', () =>
      batchAct('delete', '已删除', '确认删除选中的密钥？此操作不可恢复！'));
  }

  function openKeyModal(users) {
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>新建密钥</h3>
        <div class="modal-sub">绑定用户后按类型严格过滤；不绑定=超级密钥（全权限）。</div>
        <form id="key-form">
          <div class="row">
            <div><label>备注名</label><input type="text" name="name" placeholder="如 我的ChatGPTNextWeb" required></div>
            <div><label>每日上限（0=不限）</label><input type="number" name="daily_limit" value="0" min="0"></div>
          </div>
          <label>所属用户</label>
          <select name="user_id">
            <option value="0">— 超级密钥（全权限）—</option>
            ${users.map(u => '<option value="' + u.id + '">' + T(u.username) + '（' + (App.LEVELS[+u.level] || '未知') + '）</option>').join('')}
          </select>
          <label>密钥类型</label>
          <select name="key_type">
            <option value="0">免费（仅免费模型）</option>
            <option value="1">中等（仅中等模型）</option>
            <option value="2">高级（仅高级模型）</option>
            <option value="3">通用（免费+中等+高级模型）</option>
            <option value="4">付费（仅付费模型）</option>
            <option value="5">全权限（全部档位）</option>
          </select>
          <label>使用倾向（影响模型列表排序）</label>
          <select name="prefer">
            <option value="chat">聊天/通用（默认排序：免费优先→速度快优先）</option>
            <option value="coding">编程倾向（模型按编程参考分从高到低）</option>
          </select>
          <label><input type="checkbox" name="ds_opt" value="1"> 启用 DeepSeek 优化（自动注入 thinking + temperature=0.1）</label>
          <label><input type="checkbox" name="rep_detect" value="1"> 启用复读熔断（检测到模型复读死循环时强制截断，防止烧额度；默认关=原样透传）</label>
          <p class="modal-sub" style="margin-top:10px;">密钥由系统自动生成，创建时只展示一次，之后无法找回。</p>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">创建</button>
          </div>
        </form>
      </div>`);
    document.getElementById('key-form').addEventListener('submit', async e => {
      e.preventDefault();
      const f = e.target;
      try {
        const r = await Api.call('/api/admin.php?route=key_create', {
          method: 'POST',
          body: { name: f.name.value.trim(), user_id: +f.user_id.value, key_type: +f.key_type.value, daily_limit: +f.daily_limit.value, ds_opt: f.ds_opt ? (f.ds_opt.checked ? 1 : 0) : 0, rep_detect: f.rep_detect ? (f.rep_detect.checked ? 1 : 0) : 0, prefer: f.prefer ? f.prefer.value : 'chat' },
          csrf: true,
        });
        close();
        // 密钥只在创建时展示一次，之后无法找回
        App.modal(
          '<div class="modal" style="max-width:520px;">' +
          '<button class="modal-close" data-close>×</button>' +
          '<h3>密钥已创建</h3>' +
          '<p class="modal-sub">请立即复制保存，关闭后无法再次查看。</p>' +
          '<div class="keygen-row"><code class="mono" id="adm-newkey-once" style="flex:1;padding:9px 12px;word-break:break-all;">' + App.esc(r.key_value || '') + '</code>' +
          '<button class="btn ghost" id="adm-newkey-copy">复制</button></div>' +
          '<div class="modal-actions"><button class="btn primary" data-close>我知道了</button></div>' +
          '</div>'
        );
        document.getElementById('adm-newkey-copy').addEventListener('click', () => App.copyText(r.key_value || ''));
        App.flash('已创建');
        loadKeys();
      } catch (err) { apiErr(err); }
    });
  }

  function openTypeModal(keyId) {
    const close = App.modal(`
      <div class="modal" style="max-width:400px;">
        <button class="modal-close" data-close>×</button>
        <h3>修改密钥类型</h3>
        <p class="modal-sub">只改类型，密钥值不变，工具无需重新配置。</p>
        <form id="type-form">
          <label>新类型</label>
          <select name="key_type">
            <option value="0">免费</option>
            <option value="1">中等</option>
            <option value="2">高级</option>
            <option value="3">通用</option>
            <option value="4">付费</option>
            <option value="5">全权限</option>
          </select>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确定</button>
          </div>
        </form>
      </div>`);
    document.getElementById('type-form').addEventListener('submit', async e => {
      e.preventDefault();
      const f = e.target;
      try {
        await Api.call('/api/admin.php?route=key_type_update', { method: 'POST', body: { id: keyId, key_type: +f.key_type.value }, csrf: true });
        App.flash('已修改');
        close();
        loadKeys();
      } catch (err) { apiErr(err); }
    });
  }

  loadKeys();
})();