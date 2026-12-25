/* 管理端·模型中心（嵌入模型页「模型中心」标签）：能力定义/模型版本/上游模型/能力快照/价格版本五个区块。 */
'use strict';

window.AdminModelCenter = (() => {
  const R = window.ModelCenterRender;
  const F = window.ModelCenterForms;
  const U = window.ModelCenterUtil || {};
  const { val } = U;
  const T = App.esc;
  let root = null;
  let tabBind = null;
  let bound = false;
  const store = {};

  const SECTIONS = [
    {
      id: 'defs', label: '能力定义', addText: '能力定义', route: 'model_definitions_list', listKey: 'definitions',
      desc: '<b>能力定义</b>：登记一个模型具备哪些能力（如视觉、工具调用、思考）和参数，供模型版本引用。',
      headers: ['编号', '模型键', '范围', '能力 capabilities（JSON）', '参数 params（JSON）', '来源', '操作'],
      cols: 7, empty: '没有能力定义，点击「新增能力定义」开始登记',
      filter: () => R.defsFilter(), row: R.defsRow, form: F && F.openDefinitions,
      params: () => ({ scope: val('mc-defs-scope'), model_key: val('mc-defs-key') }),
    },
    {
      id: 'versions', label: '模型版本', addText: '模型版本', route: 'model_versions_list', listKey: 'versions',
      desc: '<b>模型版本</b>：给模型键标记版本标识与生效时间段；状态为「当前」的版本参与对外展示。',
      headers: ['编号', '模型键', '范围', '版本标识', '状态', '关联能力定义 ID', '生效开始', '生效结束', '操作'],
      cols: 9, empty: '没有模型版本，点击「新增模型版本」开始登记',
      filter: () => R.versionsFilter(), row: R.versionsRow, form: F && F.openVersions,
      params: () => ({ scope: val('mc-vers-scope'), model_key: val('mc-vers-key') }),
    },
    {
      id: 'upstream', label: '上游模型', addText: '上游模型', route: 'upstream_models_list', listKey: 'upstream_models',
      desc: '<b>上游模型</b>：登记供应商（及可选渠道）上真实存在的上游模型名，供「模型绑定」和「能力快照」引用。',
      headers: ['编号', '供应商 ID', '上游模型名', '渠道 ID', '展示名', '状态', '操作'],
      cols: 7, empty: '没有上游模型，点击「新增上游模型」开始登记',
      filter: () => R.upstreamFilter(), row: R.upstreamRow, form: F && F.openUpstream,
      params: () => ({ provider_id: val('mc-up-pid'), channel_id: val('mc-up-cid') }),
    },
    {
      id: 'snapshots', label: '能力快照（只读）', addText: '',
      desc: '<b>能力快照</b>：系统探测上游模型后记录的能力信息与哈希，只读，用于追溯某个时间点模型的能力状态。',
      route: 'model_capability_snapshots_list', listKey: 'snapshots',
      headers: ['编号', '供应商 ID', '渠道 ID', '上游模型名', '版本', '能力 capabilities（JSON）', '能力哈希', '采集来源', '采集时间'],
      cols: 9, empty: '没有能力快照',
      filter: () => R.snapshotFilter(), row: R.snapshotRow, form: null,
      params: () => ({ channel_id: val('mc-snap-cid'), upstream_model: val('mc-snap-model'), limit: val('mc-snap-limit') }),
    },
    {
      id: 'prices', label: '价格版本', addText: '价格版本', route: 'model_price_versions_list', listKey: 'price_versions',
      desc: '<b>价格版本</b>：把模型键绑定到一条价格规则并约定生效时间；具体单价在「费率规则」页维护。',
      headers: ['编号', '模型键', '范围', '价格规则 ID', '版本标识', '生效开始', '生效结束', '创建时间', '操作'],
      cols: 9, empty: '没有价格版本，点击「新增价格版本」开始登记',
      filter: () => R.priceFilter(), row: R.priceRow, form: F && F.openPrices,
      params: () => ({ scope: val('mc-pric-scope'), model_key: val('mc-pric-key') }),
    },
  ];

  const byId = id => SECTIONS.find(s => s.id === id);

  function queryString(params) {
    const q = new URLSearchParams();
    Object.keys(params || {}).forEach(k => {
      const v = params[k];
      if (v !== '' && v !== null && v !== undefined) q.set(k, v);
    });
    const s = q.toString();
    return s ? '&' + s : '';
  }

  function html() {
    if (!R || !F) {
      return '<div class="alert err">模型中心资源加载不完整，请强制刷新（Ctrl+Shift+R）后重试</div>';
    }
    const tabs = AdminTabs.build(SECTIONS.map(sec => {
      const addBtn = sec.form
        ? '<button class="btn primary" type="button" data-add="' + sec.id + '">新增' + T(sec.addText) + '</button>'
        : '';
      return {
        id: sec.id,
        label: sec.label,
        html: '<div data-sec="' + sec.id + '">'
          + '<p class="mo-desc">' + sec.desc + '</p>'
          + sec.filter()
          + '<div class="card" id="mc-' + sec.id + '-host"><div class="loading">加载中…</div></div>'
          + (addBtn ? '<div style="margin-top:12px;">' + addBtn + '</div>' : '')
          + '</div>',
      };
    }));
    tabBind = tabs.bind;
    return '<div id="mc-embed">'
      + '<div class="mo-intro"><h3>这页是干什么的</h3>'
      + '<p>阶段 3 的<b>模型注册中心</b>：把「模型叫什么、有什么能力、对应哪些上游模型、按什么价格」集中登记，'
      + '供「模型绑定」把公共模型名映射到具体的渠道和上游模型。</p>'
      + '<ul>'
      + '<li><b>能力定义</b>：模型的 capability / params 配置；<b>模型版本</b>：版本标识与生效时间段。</li>'
      + '<li><b>上游模型</b>：供应商/渠道侧真实的模型名；<b>能力快照</b>：系统探测记录（只读）；<b>价格版本</b>：模型与价格规则的生效关系。</li>'
      + '<li>每个标签页都可以先按条件筛选，再点每行的「编辑」修改；带「新增」按钮的标签页支持新建。</li>'
      + '</ul></div>'
      + tabs.html + '</div>';
  }

  async function loadSection(sec) {
    const host = root.querySelector('#mc-' + sec.id + '-host');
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

  function bindEvents() {
    if (bound) return;
    bound = true;
    const embed = root.querySelector('#mc-embed');
    embed.addEventListener('submit', ev => {
      const form = ev.target.closest('.mc-filter');
      if (!form) return;
      ev.preventDefault();
      const sec = sectionOf(form);
      if (sec) loadSection(sec);
    });
    embed.addEventListener('click', ev => {
      const reset = ev.target.closest('[data-reset]');
      if (reset) {
        const form = root.querySelector('#' + reset.dataset.reset);
        if (!form) return;
        form.reset();
        const sec = sectionOf(form);
        if (sec) loadSection(sec);
        return;
      }
      const add = ev.target.closest('[data-add]');
      if (add) {
        const sec = byId(add.dataset.add);
        if (sec && sec.form) sec.form(null, () => loadSection(sec));
        return;
      }
      const edit = ev.target.closest('[data-edit]');
      if (!edit) return;
      const sec = sectionOf(edit);
      if (!sec || !sec.form) return;
      const row = (store[sec.id] || []).find(x => String(x.id) === edit.dataset.edit);
      if (row) sec.form(row, () => loadSection(sec));
    });
  }

  function mount(host) {
    if (!R || !F || !host) return;
    root = host;
    if (!host.querySelector('#mc-embed')) return;
    if (tabBind) { tabBind(host); tabBind = null; }
    if (!bound) bindEvents();
    SECTIONS.forEach(loadSection);
  }

  return { html, mount };
})();
