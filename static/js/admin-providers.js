/* 管理端·供应商管理（嵌入模型页「供应商」标签）：列表与新增/编辑/删除（providers_list/provider_save/provider_delete）。 */
'use strict';

window.AdminProviders = (() => {
  const T = App.esc;
  const KIND = { official: '官方', aggregator: '聚合', relay: '中转' };
  let list = [];
  let embed = null;

  const statusBadge = s => +s === 1
    ? '<span class="badge ok sm">启用</span>'
    : '<span class="badge off sm">停用</span>';

  function html() {
    return `
      <div id="pv-embed">
        <div class="mo-intro">
          <h3>这页是干什么的</h3>
          <p>维护上游<b>供应商</b>的基础档案。供应商是「渠道（源）」和「模型」的归属方：先在这里登记，
          再到「渠道管理」里为它添加渠道，到「模型绑定」里按供应商/渠道把公共模型映射到上游模型。</p>
          <ul>
            <li><b>标识 code</b>：唯一，只能用小写字母、数字、下划线和短横线，最多 64 个字符，保存后不建议再改。</li>
            <li><b>状态</b>：停用后新请求不会再优先调度到该供应商的渠道。</li>
            <li><b>删除</b>：仅当该供应商下没有任何渠道时才能删除，否则请先停用或先处理其下渠道。</li>
          </ul>
        </div>
        <div class="card">
          <h3 class="mo-h3">供应商列表</h3>
          <p class="mo-desc" id="pv-count">共 0 家，启用优先、编号升序。</p>
          <div style="display:flex;justify-content:flex-end;margin-bottom:12px;">
            <button class="btn primary" id="pv-add" type="button">新增供应商</button>
          </div>
          <table>
            <thead><tr><th>编号</th><th>标识 code</th><th>名称</th><th>类型</th><th>官网</th><th>状态</th><th>备注</th><th>操作</th></tr></thead>
            <tbody id="pv-rows"><tr><td colspan="8" class="loading">加载中…</td></tr></tbody>
          </table>
        </div>
      </div>`;
  }

  async function load() {
    const tbody = embed ? embed.querySelector('#pv-rows') : null;
    if (tbody) tbody.innerHTML = '<tr><td colspan="8" class="loading">加载中…</td></tr>';
    let d;
    try { d = await Api.call('/api/admin?route=providers_list', {}, true); }
    catch (e) {
      if (tbody) tbody.innerHTML = '<tr><td colspan="8" class="empty">加载失败：' + T(e.message) + '</td></tr>';
      return;
    }
    list = d.providers || [];
    render();
  }

  function render() {
    const count = embed.querySelector('#pv-count');
    if (count) count.textContent = '共 ' + list.length + ' 家，启用优先、编号升序。';
    const tbody = embed.querySelector('#pv-rows');
    tbody.innerHTML = list.length ? list.map(p =>
      '<tr><td>' + (+p.id) + '</td><td class="mono">' + T(p.code || '') + '</td>'
      + '<td>' + T(p.name || '') + '</td>'
      + '<td>' + T(KIND[p.kind] || p.kind || '—') + '</td>'
      + '<td class="mono">' + T(p.website || '—') + '</td>'
      + '<td>' + statusBadge(p.status) + '</td>'
      + '<td>' + T(p.remark || '—') + '</td>'
      + '<td class="row-actions"><button class="btn sm" data-edit="' + (+p.id) + '">编辑</button>'
      + '<button class="btn sm danger" data-del="' + (+p.id) + '">删除</button></td></tr>'
    ).join('') : '<tr><td colspan="8" class="empty">暂无供应商，点击右上角「新增供应商」开始登记</td></tr>';
  }

  function openForm(p) {
    const isEdit = !!(p && p.id);
    const kinds = [['', '未指定'], ['official', '官方'], ['aggregator', '聚合'], ['relay', '中转']];
    const curKind = (p && p.kind) || '';
    const opts = kinds.map(([val, label]) =>
      '<option value="' + val + '"' + (curKind === val ? ' selected' : '') + '>' + label + '</option>').join('');
    const close = App.modal(`
      <div class="modal" style="max-width:480px;">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑供应商' : '新增供应商'}</h3>
        <form id="pv-form">
          <label>标识 code（必填，小写字母/数字/下划线/短横线）</label>
          <input type="text" name="code" value="${T(p ? p.code : '')}" maxlength="64" required>
          <label>名称（必填，展示用）</label>
          <input type="text" name="name" value="${T(p ? p.name : '')}" maxlength="100" required>
          <label>类型（仅用于区分展示）</label>
          <select name="kind">${opts}</select>
          <label>官网地址（可空）</label>
          <input type="text" name="website" value="${T(p ? p.website : '')}" maxlength="255">
          <label>状态</label>
          <select name="status">
            <option value="1"${(!p || +p.status) ? ' selected' : ''}>启用</option>
            <option value="0"${(p && !(+p.status)) ? ' selected' : ''}>停用</option>
          </select>
          <label>备注（可空）</label>
          <input type="text" name="remark" value="${T(p ? p.remark : '')}" maxlength="255">
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`, false);
    document.getElementById('pv-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      const body = {
        code: f.code.value.trim(),
        name: f.name.value.trim(),
        kind: f.kind.value,
        website: f.website.value.trim(),
        status: +f.status.value,
        remark: f.remark.value.trim(),
      };
      if (isEdit) body.id = +p.id;
      try {
        await Api.call('/api/admin?route=provider_save', { method: 'POST', csrf: true, body });
        close();
        App.flash('已保存供应商');
        load();
      } catch (e) { /* Api 已提示，保留弹窗供修改 */ }
    });
  }

  function mount(root) {
    embed = root.querySelector('#pv-embed') || root;
    if (!embed || embed.dataset.bound) return;
    embed.dataset.bound = '1';
    embed.querySelector('#pv-add').addEventListener('click', () => openForm(null));
    embed.querySelector('#pv-rows').addEventListener('click', ev => {
      const edit = ev.target.closest('[data-edit]');
      if (edit) {
        const p = list.find(x => (+x.id) === +edit.dataset.edit);
        if (p) openForm(p);
        return;
      }
      const del = ev.target.closest('[data-del]');
      if (!del) return;
      const id = +del.dataset.del;
      App.confirmDialog('确认删除该供应商？若有渠道挂在其下，后端会拒绝并提示先停用。', async () => {
        try {
          await Api.call('/api/admin?route=provider_delete', { method: 'POST', csrf: true, body: { id } });
          App.flash('已删除供应商');
          load();
        } catch (e) { /* Api 已提示，含后端拒绝原因 */ }
      });
    });
    load();
  }

  return { html, mount };
})();
