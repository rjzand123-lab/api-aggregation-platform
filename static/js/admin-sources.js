/* ============================================================
   管理后台 · API源（admin/sources.html）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { tierBadge, apiErr } = AdminCommon;

  async function loadSources() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=sources'); } catch (e) { return apiErr(e); }
    const srcs = d.sources || [];
    const onN = srcs.filter(s => +s.status).length;
    view.innerHTML = `
      <div class="view-head">
        <h2>API 源列表</h2>
        <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;">
          <span class="badge ok">启用 ${onN}</span>
          <span class="badge off">停用 ${srcs.length - onN}</span>
          <button class="btn primary" id="src-add" style="margin-left:6px;">＋ 新增源</button>
        </div>
      </div>
      <div class="card">
        <table>
          <tr><th>优先级</th><th>名称</th><th>分类</th><th>上游URL</th><th>密钥</th><th>模型</th><th>累计</th><th>状态</th><th>操作</th></tr>
          <tbody id="src-rows"></tbody>
        </table>
      </div>
    `;
    const tbody = document.getElementById('src-rows');
    tbody.innerHTML = srcs.length ? srcs.map(s => {
      let models = [];
      try { models = JSON.parse(s.models || '[]'); } catch (e) {}
      const keyN = (s.keys || []).filter(k => k.enabled).length;
      const visN = App.arr(s.vision_models).length;
      const modelStr = models.join(', ') + (visN ? ' 🖼' + visN : '');
      return `
      <tr>
        <td>${+s.priority}</td>
        <td><b>${T(s.name)}</b>${s.protocol === 'anthropic' ? ' <span class="badge sm mid">Anthropic</span>' : (s.protocol === 'workbuddy' ? ' <span class="badge sm mid">WorkBuddy</span>' : '')}</td>
        <td>${tierBadge(+s.tier)}</td>
        <td class="cell-fold mono" title="点击展开/收起完整URL">${T(s.base_url)}</td>
        <td><span class="badge on">${keyN} 个密钥</span></td>
        <td class="cell-fold mono" title="点击展开/收起完整模型列表">${T(modelStr)}</td>
        <td>总${+s.request_count} · 成${+s.success_count} · 败${+s.fail_count}</td>
        <td><span class="badge ${+s.status ? 'on' : 'off'} src-status" data-id="${s.id}" style="cursor:pointer;" title="点击切换启用/停用">${+s.status ? '启用' : '停用'}</span></td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="edit" data-id="${s.id}">编辑</button>
          <button class="btn sm ghost" data-act="clone" data-id="${s.id}" title="复制为「(副本)」并停用，用于同平台多 Key 主备">克隆</button>
          <button class="btn sm ghost" data-act="test" data-id="${s.id}">测试</button>
          ${(s.balance_url || '').trim() ? '<button class="btn sm ghost" data-act="balance" data-id="' + s.id + '">查余额</button>' : '<span class="btn sm ghost" style="opacity:.3;">—</span>'}
          <button class="btn sm danger" data-act="delete" data-id="${s.id}">删除</button>
        </div></td>
      </tr>`;
    }).join('') : '<tr><td colspan="9" class="empty">还没有 API 源，点击右上角「新增源」添加</td></tr>';

    // 上游URL / 模型列表：默认截断为一行（宽度由 .cell-fold 控制），点击单元格展开/收起
    tbody.querySelectorAll('.cell-fold').forEach(td => td.addEventListener('click', () => {
      td.classList.toggle('fold-open');
    }));

    tbody.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = btn.dataset.id;
      if (act === 'edit') { const s = d.sources.find(x => x.id == id); openSourceModal(s); }
      else if (act === 'test' || act === 'balance') { sourceProbe(act, id); }
      else if (act === 'clone') {
        App.confirmDialog('确认克隆该 API 源？副本将停用，名称追加「(副本)」，密钥一并复制。', () => {
          Api.call('/api/admin.php?route=source_clone', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已克隆，副本默认停用'); loadSources(); }).catch(apiErr);
        });
      }
      else if (act === 'delete') {
        App.confirmDialog('确认删除该 API 源？（其全部密钥一并删除）', () => {
          Api.call('/api/admin.php?route=source_delete', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已删除'); loadSources(); }).catch(apiErr);
        });
      }
    }));
    // 状态徽标：点击直接切换启用/停用
    tbody.querySelectorAll('.src-status').forEach(b => b.addEventListener('click', () => {
      Api.call('/api/admin.php?route=source_toggle', { method: 'POST', body: { id: b.dataset.id }, csrf: true })
        .then(() => { App.flash('已切换'); loadSources(); }).catch(apiErr);
    }));
    document.getElementById('src-add').addEventListener('click', () => openSourceModal(null));
  }

  function sourceProbe(act, id) {
    Api.call('/api/admin.php?route=' + (act === 'test' ? 'source_test' : 'balance'), { method: 'POST', body: { id }, csrf: true })
      .then(d => {
        let msg = d.message || '连接正常';
        if (act === 'test' && d.model) msg += `（模型 ${d.model} · ${d.ms ?? 0}ms）`;
        App.flash(msg);
      })
      .catch(e => App.flash(e.message, true));
  }

  function openSourceModal(src) {
    SourceModal.open({ src, mode: 'admin', onSaved: loadSources });
  }

  loadSources();
})();