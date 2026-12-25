/* 模型中心 · 主控（登录 / 标签装配 / 五个区块加载筛选 / 编辑入口） */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const R = window.ModelCenterRender;
  const F = window.ModelCenterForms;
  const { val } = window.ModelCenterUtil;
  if (!R || !F) {
    view.innerHTML = '<div class="alert err">页面资源加载不完整，请强制刷新（Ctrl+Shift+R）后重试</div>';
    return;
  }

  const store = {};
  const T = App.esc;

  function queryString(params) {
    const q = new URLSearchParams();
    Object.keys(params).forEach(k => {
      const v = params[k];
      if (v !== '' && v !== null && v !== undefined) q.set(k, v);
    });
    const s = q.toString();
    return s ? '&' + s : '';
  }

  const SECTIONS = [
    {
      id: 'defs', label: '能力定义', route: 'model_definitions_list', listKey: 'definitions',
      headers: ['ID', '模型键', 'scope', 'capabilities', 'params', '来源', '操作'],
      cols: 7, empty: '没有能力定义',
      filter: R.defsFilter, row: R.defsRow, form: F.openDefinitions,
      params: () => ({ scope: val('mc-defs-scope'), model_key: val('mc-defs-key') }),
    },
    {
      id: 'versions', label: '模型版本', route: 'model_versions_list', listKey: 'versions',
      headers: ['ID', '模型键', 'scope', '版本', '状态', '能力定义 ID', '生效开始', '生效结束', '操作'],
      cols: 9, empty: '没有模型版本',
      filter: R.versionsFilter, row: R.versionsRow, form: F.openVersions,
      params: () => ({ scope: val('mc-vers-scope'), model_key: val('mc-vers-key') }),
    },
    {
      id: 'upstream', label: '上游模型', route: 'upstream_models_list', listKey: 'upstream_models',
      headers: ['ID', '供应商', '上游模型', '渠道', '展示名', '状态', '操作'],
      cols: 7, empty: '没有上游模型',
      filter: R.upstreamFilter, row: R.upstreamRow, form: F.openUpstream,
      params: () => ({ provider_id: val('mc-up-pid'), channel_id: val('mc-up-cid') }),
    },
    {
      id: 'snapshots', label: '能力快照（只读）',
      route: 'model_capability_snapshots_list', listKey: 'snapshots',
      headers: ['ID', '供应商', '渠道', '上游模型', '版本', 'capabilities', '能力哈希', '采集来源', '时间'],
      cols: 9, empty: '没有能力快照',
      filter: R.snapshotFilter, row: R.snapshotRow, form: null,
      params: () => ({
        channel_id: val('mc-snap-cid'),
        upstream_model: val('mc-snap-model'),
        limit: val('mc-snap-limit'),
      }),
    },
    {
      id: 'prices', label: '价格版本', route: 'model_price_versions_list', listKey: 'price_versions',
      headers: ['ID', '模型键', 'scope', '价格规则 ID', '版本', '生效开始', '生效结束', '创建时间', '操作'],
      cols: 9, empty: '没有价格版本',
      filter: R.priceFilter, row: R.priceRow, form: F.openPrices,
      params: () => ({ scope: val('mc-pric-scope'), model_key: val('mc-pric-key') }),
    },
  ];

  const byId = id => SECTIONS.find(s => s.id === id);

  async function loadSection(sec) {
    const host = document.getElementById('mc-' + sec.id + '-host');
    if (!host) return;
    host.innerHTML = '<div class="loading">加载中…</div>';
    try {
      const data = await Api.call('/api/admin?route=' + sec.route + queryString(sec.params()), {}, true);
      const list = Array.isArray(data[sec.listKey]) ? data[sec.listKey] : [];
      store[sec.id] = list;
      host.innerHTML = R.table(sec.headers, list.map(sec.row).join(''), sec.cols, sec.empty);
    } catch (e) {
      host.innerHTML = '<div class="empty">加载失败：' + T(e && e.message ? e.message : '未知错误') + '</div>';
    }
  }

  function sectionOf(el) {
    const wrap = el.closest('[data-sec]');
    return wrap ? byId(wrap.dataset.sec) : null;
  }

  view.addEventListener('submit', ev => {
    const form = ev.target.closest('.mc-filter');
    if (!form) return;
    ev.preventDefault();
    const sec = sectionOf(form);
    if (sec) loadSection(sec);
  });

  view.addEventListener('click', ev => {
    const reset = ev.target.closest('[data-reset]');
    if (reset) {
      const form = document.getElementById(reset.dataset.reset);
      if (!form) return;
      form.reset();
      const sec = sectionOf(form);
      if (sec) loadSection(sec);
      return;
    }
    const edit = ev.target.closest('[data-edit]');
    if (!edit) return;
    const sec = sectionOf(edit);
    if (!sec || !sec.form) return;
    const row = (store[sec.id] || []).find(x => String(x.id) === edit.dataset.edit);
    if (row) sec.form(row, () => loadSection(sec));
  });

  const tabs = AdminTabs.build(SECTIONS.map(sec => ({
    id: sec.id,
    label: sec.label,
    html: '<div data-sec="' + sec.id + '">' + sec.filter()
      + '<div class="card" id="mc-' + sec.id + '-host"><div class="loading">加载中…</div></div></div>',
  })));
  view.innerHTML = '<div class="view-head"><h2>模型中心</h2>'
    + '<p class="hint" style="margin:4px 0 0;">阶段 3 模型注册中心：能力定义、模型版本、'
    + '上游模型、能力快照（只读）与价格版本。</p></div>'
    + tabs.html;
  tabs.bind();
  SECTIONS.forEach(loadSection);
})();
