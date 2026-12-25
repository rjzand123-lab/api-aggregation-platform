/* 管理端·供应商管理：列表与新增/编辑/删除（providers_list/provider_save/provider_delete） */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const KIND = { official: '官方', aggregator: '聚合', relay: '中转' };
  let list = [];

  const statusBadge = s => +s === 1
    ? '<span class="badge ok sm">启用</span>'
    : '<span class="badge off sm">停用</span>';

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin?route=providers_list', {}, true); }
    catch (e) { view.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>'; return; }
    list = d.providers || [];
    render();
  }

  function render() {
    const rows = list.length ? list.map(p =>
      '<tr><td>' + (+p.id) + '</td><td class="mono">' + T(p.code || '') + '</td>'
      + '<td>' + T(p.name || '') + '</td>'
      + '<td>' + T(KIND[p.kind] || p.kind || '—') + '</td>'
      + '<td class="mono">' + T(p.website || '—') + '</td>'
      + '<td>' + statusBadge(p.status) + '</td>'
      + '<td>' + T(p.remark || '—') + '</td>'
      + '<td><button class="btn sm" data-edit="' + (+p.id) + '">编辑</button> '
      + '<button class="btn sm danger" data-del="' + (+p.id) + '">删除</button></td></tr>'
    ).join('') : '<tr><td colspan="8" class="empty">暂无供应商</td></tr>';

    view.innerHTML = `
      <div class="view-head">
        <h2>供应商管理</h2>
        <p class="hint" style="margin:4px 0 0;">维护上游供应商基础信息；code 只能包含小写字母、数字、下划线和短横线（≤64 字符）。</p>
      </div>
      <div class="card">
        <div style="display:flex;justify-content:flex-end;margin-bottom:8px;">
          <button class="btn primary" id="pv-add">新增供应商</button>
        </div>
        <table>
          <tr><th>编号</th><th>code</th><th>名称</th><th>类型</th><th>网址</th><th>状态</th><th>备注</th><th>操作</th></tr>
          ${rows}
        </table>
      </div>`;
    document.getElementById('pv-add').addEventListener('click', () => openForm(null));
    view.querySelectorAll('[data-edit]').forEach(btn => btn.addEventListener('click', () => {
      const p = list.find(x => (+x.id) === +btn.dataset.edit);
      if (p) openForm(p);
    }));
    view.querySelectorAll('[data-del]').forEach(btn => btn.addEventListener('click', () => {
      const id = +btn.dataset.del;
      App.confirmDialog('确认删除该供应商？', async () => {
        try {
          await Api.call('/api/admin?route=provider_delete', { method: 'POST', csrf: true, body: { id } });
          App.flash('已删除供应商');
          load();
        } catch (e) { /* Api 已提示，含后端拒绝原因 */ }
      });
    }));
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
          <label>code（必填，小写字母/数字/下划线/短横线）</label>
          <input type="text" name="code" value="${T(p ? p.code : '')}" maxlength="64" required>
          <label>名称（必填）</label>
          <input type="text" name="name" value="${T(p ? p.name : '')}" maxlength="100" required>
          <label>类型</label>
          <select name="kind">${opts}</select>
          <label>网址</label>
          <input type="text" name="website" value="${T(p ? p.website : '')}" maxlength="255">
          <label>状态</label>
          <select name="status">
            <option value="1"${(!p || +p.status) ? ' selected' : ''}>启用</option>
            <option value="0"${(p && !(+p.status)) ? ' selected' : ''}>停用</option>
          </select>
          <label>备注</label>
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

  load();
})();
