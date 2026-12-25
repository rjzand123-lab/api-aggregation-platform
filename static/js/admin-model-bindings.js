/* 管理端·模型绑定（嵌入模型页「模型绑定」标签）：绑定列表筛选/保存/删除与 abilities 重建。 */
'use strict';

window.AdminModelBindings = (() => {
  const T = App.esc;
  const ACC = window.ModelBindingsAccounts;
  const state = { public_model: '', channel_id: '', provider_id: '', status: '', limit: '100' };
  let list = [];
  let embed = null;

  function buildUrl() {
    const p = new URLSearchParams();
    if (state.public_model) p.set('public_model', state.public_model);
    if (state.channel_id) p.set('channel_id', state.channel_id);
    if (state.provider_id) p.set('provider_id', state.provider_id);
    if (state.status !== '') p.set('status', state.status);
    if (state.limit) p.set('limit', state.limit);
    const q = p.toString();
    return '/api/admin?route=model_bindings_list' + (q ? '&' + q : '');
  }

  async function load() {
    const tbody = document.getElementById('mb-rows');
    if (tbody) tbody.innerHTML = '<tr><td colspan="10" class="loading">加载中…</td></tr>';
    let d;
    try { d = await Api.call(buildUrl(), {}, true); }
    catch (e) {
      if (tbody) tbody.innerHTML = '<tr><td colspan="10" class="empty">加载失败：' + T(e.message) + '</td></tr>';
      return;
    }
    list = d.bindings || [];
    fill();
  }

  function html() {
    return `
      <div id="mb-embed">
        <div class="mo-intro">
          <h3>这页是干什么的</h3>
          <p>把用户请求的<b>公共模型名</b>（如 <code>gpt-4o</code>）映射到某个<b>渠道</b>上的<b>上游模型名</b>。调度时会按这里的绑定挑选可用渠道，
          再根据优先级与状态决定先后；同渠道同上游模型只能绑定到一个公共模型。</p>
          <ul>
            <li><b>新增/编辑</b>：公共模型名必填（不能含 <code>/</code> 或为 <code>*</code>）；渠道 ID 必填；优先级数值越小越优先（默认 100）。</li>
            <li><b>重建 abilities 索引</b>：把当前启用的绑定同步成调度用的模型能力索引；改了绑定但线上不生效时可以点这里。</li>
            <li><b>账号授权视图</b>：下方卡片按渠道列出账号及「上游模型 → 公共模型」授权，只读。</li>
          </ul>
        </div>
        <div class="card">
          <div class="mo-h3">绑定的公共模型 → 上游模型</div>
          <p class="mo-desc" id="mb-count">共 0 条。按条件筛选后，可对单条绑定编辑或删除。</p>
          <form id="mb-filter" class="mo-filter">
            <div class="mo-f" style="flex:0 1 180px;"><label>公共模型</label>
              <input type="text" id="mb-f-public" value="${T(state.public_model)}" placeholder="如 gpt-4o"></div>
            <div class="mo-f" style="flex:0 1 130px;"><label>渠道 ID</label>
              <input type="number" id="mb-f-channel" min="0" step="1" value="${T(state.channel_id)}"></div>
            <div class="mo-f" style="flex:0 1 130px;"><label>供应商 ID</label>
              <input type="number" id="mb-f-provider" min="0" step="1" value="${T(state.provider_id)}"></div>
            <div class="mo-f" style="flex:0 1 120px;"><label>状态</label>
              <select id="mb-f-status">
                <option value="">全部</option><option value="1">启用</option><option value="0">停用</option>
              </select></div>
            <div class="mo-f" style="flex:0 1 100px;"><label>返回条数</label>
              <input type="number" id="mb-f-limit" min="1" step="1" value="${T(state.limit)}"></div>
            <button class="btn" type="submit">筛选</button>
            <button class="btn ghost" type="button" id="mb-reset">重置</button>
            <button class="btn primary" type="button" id="mb-add">新增绑定</button>
            <button class="btn ghost" type="button" id="mb-rebuild">重建 abilities 索引</button>
          </form>
          <table>
            <thead><tr><th>编号</th><th>公共模型</th><th>供应商 ID</th><th>渠道 ID</th><th>上游模型</th><th>上游模型 ID</th><th>优先级</th><th>状态</th><th>来源</th><th>操作</th></tr></thead>
            <tbody id="mb-rows"><tr><td colspan="10" class="loading">加载中…</td></tr></tbody>
          </table>
        </div>
        ${ACC ? ACC.html() : '<div class="alert err">账号授权模块未加载，请刷新重试</div>'}
      </div>`;
  }

  function bindShell(root) {
    document.getElementById('mb-filter').addEventListener('submit', ev => {
      ev.preventDefault();
      state.public_model = document.getElementById('mb-f-public').value.trim();
      state.channel_id = document.getElementById('mb-f-channel').value.trim();
      state.provider_id = document.getElementById('mb-f-provider').value.trim();
      state.status = document.getElementById('mb-f-status').value;
      state.limit = document.getElementById('mb-f-limit').value.trim();
      load();
    });
    document.getElementById('mb-reset').addEventListener('click', () => {
      state.public_model = ''; state.channel_id = ''; state.provider_id = ''; state.status = ''; state.limit = '100';
      document.getElementById('mb-f-public').value = '';
      document.getElementById('mb-f-channel').value = '';
      document.getElementById('mb-f-provider').value = '';
      document.getElementById('mb-f-status').value = '';
      document.getElementById('mb-f-limit').value = '100';
      load();
    });
    document.getElementById('mb-add').addEventListener('click', () => openForm(null));
    document.getElementById('mb-rebuild').addEventListener('click', () => {
      App.confirmDialog('重建 abilities 索引会按当前启用的绑定重新生成调度用模型索引，确认继续？', async () => {
        try {
          const r = await Api.call('/api/admin?route=abilities_rebuild', { method: 'POST', csrf: true });
          App.flash('已重建 abilities，共 ' + (+r.count || 0) + ' 条');
          load();
        } catch (e) { /* Api 已提示 */ }
      });
    });
    if (ACC) { ACC.bind(root); ACC.load(); }
  }

  function fill() {
    const count = document.getElementById('mb-count');
    if (count) count.textContent = '共 ' + list.length + ' 条。按条件筛选后，可对单条绑定编辑或删除。';
    const tbody = document.getElementById('mb-rows');
    if (!tbody) return;
    tbody.innerHTML = list.length ? list.map(b =>
      '<tr><td>' + (+b.id) + '</td><td class="mono">' + T(b.public_model || '') + '</td>'
      + '<td>' + (b.provider_id != null ? (+b.provider_id) : '—') + '</td>'
      + '<td>' + (b.channel_id != null ? (+b.channel_id) : '—') + '</td>'
      + '<td class="mono">' + T(b.upstream_model || '') + '</td>'
      + '<td>' + (b.upstream_model_id != null ? (+b.upstream_model_id) : '—') + '</td>'
      + '<td>' + (+b.priority || 0) + '</td>'
      + '<td>' + (+b.status === 1 ? '<span class="badge ok sm">启用</span>' : '<span class="badge off sm">停用</span>') + '</td>'
      + '<td>' + T(b.migrated_from || '—') + '</td>'
      + '<td class="row-actions"><button class="btn sm" data-edit="' + (+b.id) + '">编辑</button>'
      + '<button class="btn sm danger" data-del="' + (+b.id) + '">删除</button></td></tr>'
    ).join('') : '<tr><td colspan="10" class="empty">暂无绑定，点击「新增绑定」登记一条</td></tr>';
  }

  function openForm(b) {
    const isEdit = !!(b && b.id);
    const v = x => T(x == null ? '' : x);
    const prio = b && b.priority != null ? b.priority : 100;
    const close = App.modal(`
      <div class="modal" style="max-width:520px;">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑绑定' : '新增绑定'}</h3>
        <p class="modal-sub">公共模型名对外展示，上游模型名是渠道接口里实际使用的名字；同渠道同上游模型只能绑定一个公共模型。</p>
        <form id="mb-form">
          <label>公共模型名（必填，如 gpt-4o，不能含 / 或为 *）</label>
          <input type="text" name="public_model" value="${v(b && b.public_model)}" required>
          <label>供应商 ID（可空，按供应商范围匹配）</label>
          <input type="number" name="provider_id" min="0" step="1" value="${v(b && b.provider_id)}">
          <label>渠道 ID（必填，大于 0）</label>
          <input type="number" name="channel_id" min="0" step="1" value="${v(b && b.channel_id)}">
          <label>上游模型名（必填）</label>
          <input type="text" name="upstream_model" value="${v(b && b.upstream_model)}" required>
          <label>上游模型 ID（可空，对应「模型中心-上游模型」编号）</label>
          <input type="number" name="upstream_model_id" min="0" step="1" value="${v(b && b.upstream_model_id)}">
          <label>优先级（默认 100，数值越小越优先）</label>
          <input type="number" name="priority" min="0" step="1" value="${v(prio)}">
          <label>来源标记（可空，默认 manual 手工）</label>
          <input type="text" name="migrated_from" value="${v(b && b.migrated_from)}">
          <label>状态</label>
          <select name="status">
            <option value="1"${(!b || +b.status) ? ' selected' : ''}>启用</option>
            <option value="0"${(b && !(+b.status)) ? ' selected' : ''}>停用</option>
          </select>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`, false);
    document.getElementById('mb-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      const body = {
        public_model: f.public_model.value.trim(),
        upstream_model: f.upstream_model.value.trim(),
        priority: f.priority.value === '' ? 0 : +f.priority.value,
        status: +f.status.value,
      };
      if (isEdit) body.id = +b.id;
      const pid = +f.provider_id.value;
      if (pid > 0) body.provider_id = pid;
      const cid = +f.channel_id.value;
      if (cid > 0) body.channel_id = cid;
      const umid = +f.upstream_model_id.value;
      if (umid > 0) body.upstream_model_id = umid;
      const mf = f.migrated_from.value.trim();
      if (mf) body.migrated_from = mf;
      try {
        await Api.call('/api/admin?route=model_bindings_save', { method: 'POST', csrf: true, body });
        close();
        App.flash('已保存绑定');
        load();
      } catch (e) { /* Api 已提示，保留弹窗供修改 */ }
    });
  }

  function mount(root) {
    embed = root.querySelector('#mb-embed') || root;
    if (!embed || embed.dataset.bound) return;
    embed.dataset.bound = '1';
    embed.querySelector('#mb-rows').addEventListener('click', ev => {
      const edit = ev.target.closest('[data-edit]');
      if (edit) {
        const b = list.find(x => (+x.id) === +edit.dataset.edit);
        if (b) openForm(b);
        return;
      }
      const del = ev.target.closest('[data-del]');
      if (!del) return;
      const id = +del.dataset.del;
      App.confirmDialog('确认删除该绑定？删除后走这条映射的请求将不再命中该渠道。', async () => {
        try {
          await Api.call('/api/admin?route=model_bindings_delete', { method: 'POST', csrf: true, body: { id } });
          App.flash('已删除绑定');
          load();
        } catch (e) { /* Api 已提示 */ }
      });
    });
    bindShell(embed);
    load();
  }

  return { html, mount };
})();
