/* ============================================================
   管理后台 · 模型页（模型管理 / 模型中心 / 模型绑定 / 供应商）
   职责：模型管理标签的列表/筛选/表格/分页；另三个标签嵌入对应模块。
   依赖：common.js、api.js、admin-common.js、admin-tabs.js、
         admin-models-render.js、admin-models-actions.js、
         admin-model-center*.js、admin-model-bindings*.js、admin-providers.js
   接口：GET  route=models（q/status/hint/page/size）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  const R = window.ModelsRender;
  const A = window.ModelsActions;
  if (!R || !A) {
    view.innerHTML = '<div class="alert err">页面资源加载不完整，请强制刷新（Ctrl+Shift+R）后重试</div>';
    return;
  }
  const MC = window.AdminModelCenter;
  const MB = window.AdminModelBindings;
  const PV = window.AdminProviders;
  const missing = msg => '<div class="alert err">' + msg + '，请强制刷新（Ctrl+Shift+R）后重试</div>';

  // 模型管理筛选状态：q 模型名 / status 可见性（1可见 0隐藏）/ hint 快捷筛选 / chtype 渠道类型（纯前端）/ page 页码
  const state = { q: '', status: '', hint: '', chtype: '', page: 1, size: 50 };
  let data = { items: [], total: 0, page: 1, size: 50, summary: {} };
  let timer = null; // 搜索防抖句柄（300ms）

  const hostEl = () => document.getElementById('m-host');
  const hasFilter = () => !!(state.q || state.status !== '' || state.hint || state.chtype);
  const findItem = name => (data.items || []).find(x => x.model_name === name);

  function buildUrl() {
    const q = new URLSearchParams({ page: state.page, size: state.size });
    if (state.q) q.set('q', state.q);
    if (state.status !== '') q.set('status', state.status);
    if (state.hint) q.set('hint', state.hint);
    return '/api/admin?route=models&' + q.toString();
  }

  /** 拉列表：首次建壳，之后只局部刷新徽章/表格/翻页器（保住搜索框焦点） */
  async function load() {
    const host = hostEl();
    const first = !document.getElementById('m-rows');
    if (first) host.innerHTML = '<div class="loading">加载中…</div>';
    else document.getElementById('m-rows').innerHTML = '<tr><td colspan="9" class="loading">加载中…</td></tr>';
    try {
      data = await Api.call(buildUrl());
    } catch (e) {
      apiErr(e);
      if (first) { host.innerHTML = '<div class="alert err">模型列表加载失败，请稍后重试</div>'; return; }
      fill(); // 保留上次数据，避免表格停在「加载中」
      return;
    }
    if (!document.getElementById('m-rows')) shell();
    fill();
  }

  /** 模型管理标签骨架（统计徽章 + 筛选表单 + 表格 + 翻页器），只构建一次 */
  function shell() {
    hostEl().innerHTML = `
      <div class="view-head">
        <h2>模型管理</h2>
        <div id="m-badges" style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;"></div>
      </div>
      <div class="card">
        <form id="m-filter" style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;">
          <div style="min-width:220px;"><label>模型名</label>
            <input type="text" id="f-q" value="${T(state.q)}" placeholder="输入模型名搜索"></div>
          <div style="min-width:120px;"><label>状态</label>
            <select id="f-status">
              <option value="">全部</option><option value="1">可见</option><option value="0">隐藏</option>
            </select></div>
          <div style="min-width:150px;"><label>筛选</label>
            <select id="f-hint">
              <option value="">全部</option><option value="no_channel">无渠道</option>
              <option value="unused">近30天未使用</option>
            </select></div>
          <div style="min-width:150px;"><label>渠道类型</label><select id="f-chtype"><option value="">全部</option><option value="normal">含普通渠道</option><option value="relay">仅反代渠道</option></select></div>
          <button class="btn" type="submit">筛选</button>
          <button class="btn ghost" type="button" id="f-reset">重置</button>
        </form>
        <table style="margin-top:6px;">
          <tr><th>模型名</th><th>厂商</th><th>渠道数</th><th>倍率</th>
            <th>标签</th><th>近30天请求</th><th>状态</th><th>操作</th></tr>
          <tbody id="m-rows"></tbody>
        </table>
        <div class="pager" id="m-pager"></div>
      </div>`;
    document.getElementById('f-status').value = state.status;
    document.getElementById('f-hint').value = state.hint;
    bindShell();
  }

  /** 骨架事件：搜索防抖、状态下拉、hint 下拉、重置、徽章筛选、翻页（均重置页码为 1） */
  function bindShell() {
    document.getElementById('m-filter').addEventListener('submit', ev => {
      ev.preventDefault();
      state.q = document.getElementById('f-q').value.trim();
      state.page = 1;
      load();
    });
    document.getElementById('f-q').addEventListener('input', ev => {
      clearTimeout(timer);
      timer = setTimeout(() => {
        state.q = ev.target.value.trim();
        state.page = 1;
        load();
      }, 300);
    });
    document.getElementById('f-status').addEventListener('change', ev => {
      state.status = ev.target.value;
      state.page = 1;
      load();
    });
    document.getElementById('f-hint').addEventListener('change', ev => {
      state.hint = ev.target.value;
      state.page = 1;
      load();
    });
    // 渠道类型为纯前端筛选：不请求后端，直接按当前页数据重渲染
    document.getElementById('f-chtype').addEventListener('change', ev => { state.chtype = ev.target.value; fill(); });
    document.getElementById('f-reset').addEventListener('click', () => {
      clearTimeout(timer); state.q = ''; state.status = ''; state.hint = ''; state.chtype = ''; state.page = 1;
      document.getElementById('f-q').value = ''; document.getElementById('f-status').value = ''; document.getElementById('f-hint').value = ''; document.getElementById('f-chtype').value = '';
      load();
    });
    // 统计徽章：点击改为「独占快捷筛选」——可见/隐藏走 status，无渠道/无价格走 hint，
    // 总模型清空两者；页码统一重置为 1
    document.getElementById('m-badges').addEventListener('click', ev => {
      const b = ev.target.closest('[data-filter]');
      if (!b) return;
      const f = b.dataset.filter;
      state.hint = '';
      state.status = '';
      if (f === 'status:1' || f === 'status:0') state.status = f.slice(7);
      else if (f !== 'all') state.hint = f.slice(5);
      state.page = 1;
      document.getElementById('f-status').value = state.status;
      document.getElementById('f-hint').value = state.hint;
      load();
    });
    // 翻页（容器常驻，只替换 innerHTML，事件委托在壳上绑定一次）
    document.getElementById('m-pager').addEventListener('click', ev => {
      const a = ev.target.closest('[data-pg]');
      if (!a) return;
      ev.preventDefault();
      state.page = +a.dataset.pg;
      load();
    });
  }

  /** 渲染徽章、表格、翻页器，并给新行绑定交互 */
  function fill() {
    const s = data.summary || {};
    const badges = [
      ['总模型', s.total, 'all', 'on'], ['可见', s.visible, 'status:1', 'ok'],
      ['隐藏', s.hidden, 'status:0', 'off'], ['无渠道', s.no_channel, 'hint:no_channel', 'warn'],
    ];
    document.getElementById('m-badges').innerHTML = badges.map(([label, n, filter, cls]) => {
      const active = filter === 'all'
        ? (!state.hint && state.status === '')
        : filter === 'status:' + state.status || filter === 'hint:' + state.hint;
      return '<span class="badge ' + cls + '" data-filter="' + filter + '" style="cursor:pointer;' +
        (active ? 'box-shadow:0 0 0 2px currentColor;' : '') + '" title="点击筛选：' + label + '">' +
        label + ' ' + (+n || 0) + '</span>';
    }).join(' ');

    // 渠道类型为纯前端筛选（数据量小），在该页数据上过滤后再渲染
    const items = R.filterChannels(data.items || [], state.chtype);
    document.getElementById('m-rows').innerHTML = items.length
      ? items.map(it => R.row(it)).join('')
      : R.empty(hasFilter());
    const pages = Math.ceil((+data.total || 0) / (+data.size || state.size));
    document.getElementById('m-pager').innerHTML = R.pager(+data.page || 1, pages);
    bindRows();
  }

  /** 行内交互：模型名/操作→编辑弹窗；渠道数→展开明细；开关→model_toggle */
  function bindRows() {
    const tbody = document.getElementById('m-rows');
    tbody.querySelectorAll('[data-edit]').forEach(el => el.addEventListener('click', ev => {
      ev.preventDefault();
      const it = findItem(el.closest('tr').dataset.model);
      if (it) A.edit(it, msg => { App.flash(msg); load(); });
    }));
    tbody.querySelectorAll('[data-ch]').forEach(btn => btn.addEventListener('click', () => {
      const det = btn.closest('tr').nextElementSibling;
      if (det) det.style.display = det.style.display === 'none' ? '' : 'none';
    }));
    tbody.querySelectorAll('[data-tg]').forEach(inp => inp.addEventListener('change', () => {
      A.toggle(inp, (name, status, msg) => {
        const it = findItem(name);
        if (it) it.status = status; // 局部更新该行数据，不整页刷新
        App.flash(msg);
      });
    }));
  }

  const tabs = AdminTabs.build([
    { id: 'manage', label: '模型管理', html: '<div id="m-host"><div class="loading">加载中…</div></div>' },
    { id: 'center', label: '模型中心', html: MC ? MC.html() : missing('模型中心资源未加载') },
    { id: 'bindings', label: '模型绑定', html: MB ? MB.html() : missing('模型绑定资源未加载') },
    { id: 'providers', label: '供应商', html: PV ? PV.html() : missing('供应商资源未加载') },
  ]);
  view.innerHTML = tabs.html;
  tabs.bind(view);
  if (MC) MC.mount(view);
  if (MB) MB.mount(view);
  if (PV) PV.mount(view);
  load();
})();
