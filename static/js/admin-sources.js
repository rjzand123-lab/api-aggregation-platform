/* 管理后台 · API源（admin/sources.html）：列出全部源（含反代渠道）→ 档位 TAB 过滤 → 排序 → 渲染表格与汇总条。
   行内交互在 admin-sources-actions.js，协议自检在 admin-sources-probe.js；
   底部「健康与熔断」区域由 admin-sources-ops.js 挂载。
   依赖：common.js、api.js、admin-common.js、admin-sources-row/detail/actions/probe.js */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');

  // 列宽由 <colgroup> 比例 + table-layout:fixed 控制（样式见 admin-sources-table.css）；
  // 类名与 admin-sources-row.js 的单元格 class 一一对应，改一处必须同步另一处。
  const COLS = [
    ['col-priority', '优先级'],
    ['col-name', '名称 / 协议'],
    ['col-tier', '分类'],
    ['col-acc', '账号'],
    ['col-credit', '积分'],
    ['col-url', '上游URL'],
    ['col-keys', '密钥'],
    ['col-models', '模型'],
    ['col-ratio', '预算量尺'],
    ['col-cum', '累计'],
    ['col-status', '状态'],
    ['col-ops', '操作'],
  ];
  const COLGROUP = '<colgroup>'
    + COLS.map(([cls]) => '<col class="' + cls + '">').join('')
    + '</colgroup>';
  const HEAD = '<tr>'
    + '<th class="col-priority">优先级</th>'
    + '<th class="col-name">名称 / 协议</th>'
    + '<th class="col-tier">分类</th>'
    + '<th class="col-acc">账号</th>'
    + '<th class="col-credit">积分</th>'
    + '<th class="col-url">上游URL</th>'
    + '<th class="col-keys">密钥</th>'
    + '<th class="col-models">模型</th>'
    + '<th class="col-ratio">预算量尺</th>'
    + '<th class="col-cum">累计</th>'
    + '<th class="col-status">状态</th>'
    + '<th class="col-ops">操作</th>'
    + '</tr>';
  const COL_N = 12; // 空行占位要跨的列数，改表头必须同步改这里

  // 等级 TAB：档位 0=初级 1=中级 2=高级 3=最高（历史值 4 归入最高档，筛「最高」时一并算上）。
  // 标签文案不带「（免费）」，档位就叫初级。
  let allSrcs = [];
  let tierFilter = '0';
  let sortMode = 'status-priority';

  const TIER_TABS = [
    ['0', '初级'],
    ['1', '中级'],
    ['2', '高级'],
    ['3', '最高'],
  ];

  const SORT_OPTS = [
    ['status-priority', '状态优先（启用在前）→ 优先级升序'],
    ['priority-asc', '优先级升序（1→大）'],
    ['priority-desc', '优先级降序（大→1）'],
    ['status-asc', '状态升序（启用在前）'],
    ['status-desc', '状态降序（停用在前）'],
  ];

  /** 某源是否属于指定档位（历史值 4 归入最高档） */
  function inTier(s, tier) {
    const t = +s.tier;
    return tier === '3' ? (t === 3 || t === 4) : String(t) === tier;
  }

  /** 按当前 TAB 过滤 + 按当前排序规则排序 */
  function filtered() {
    const list = allSrcs.filter(s => inTier(s, tierFilter));
    const byPriority = (a, b) => (+a.priority || 0) - (+b.priority || 0)
      || (+a.id || 0) - (+b.id || 0);
    const byStatusPriority = (a, b) => (+b.status ? 1 : 0) - (+a.status ? 1 : 0)
      || byPriority(a, b);
    switch (sortMode) {
      case 'priority-asc':
        return list.slice().sort(byPriority);
      case 'priority-desc':
        return list.slice().sort((a, b) => (+b.priority || 0) - (+a.priority || 0)
          || (+a.id || 0) - (+b.id || 0));
      case 'status-asc':
        return list.slice().sort(byStatusPriority);
      case 'status-desc':
        return list.slice().sort((a, b) => (+a.status ? 1 : 0) - (+b.status ? 1 : 0)
          || byPriority(a, b));
      default:
        return list.slice().sort(byStatusPriority);
    }
  }

  /** 每个 TAB 上的源数（不随当前 TAB 变化，一次算清） */
  function tierCounts() {
    const out = {};
    TIER_TABS.forEach(([v]) => { out[v] = allSrcs.filter(s => inTier(s, v)).length; });
    return out;
  }

  async function loadSources() {
    if (!document.getElementById('src-list-host')) view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin?route=sources'); } catch (e) { return AdminCommon.apiErr(e); }
    // 2026-12-07：不再过滤 is_relay——反代渠道已并入本页
    allSrcs = (d.sources || []);
    renderList();
    if (typeof AdminSourcesOps !== 'undefined') AdminSourcesOps.syncSources(allSrcs);
  }

  /** 渲染列表（含等级 TAB 与排序）。切换 TAB / 排序只重渲染，不重新请求后端 */
  function renderList() {
    // 重绘会移除账号格，先关闭挂在 body 上的账号浮层，避免残留旧内容
    if (window.AdminSourcesActions && AdminSourcesActions.closeAccPop) AdminSourcesActions.closeAccPop();
    if (!document.getElementById('src-list-host')) {
      view.innerHTML = '<div id="src-list-host"></div><div id="src-ops-slot"></div>';
      if (typeof AdminSourcesOps !== 'undefined') {
        AdminSourcesOps.mount(document.getElementById('src-ops-slot'), () => allSrcs);
      }
    }
    const host = document.getElementById('src-list-host');
    const srcs = filtered();
    const onN = srcs.filter(s => +s.status).length;
    const offN = srcs.length - onN;
    const totalN = allSrcs.length;
    const counts = tierCounts();
    const rows = srcs.length ? srcs.map(window.AdminSourcesRow.rowHtml).join('')
      : (totalN
        ? '<tr><td colspan="' + COL_N + '" class="empty">该等级下还没有源</td></tr>'
        : '<tr><td colspan="' + COL_N + '" class="empty">还没有源，点右上角「＋ 新增」添加</td></tr>');
    // 顶部汇总条（2026-12-07 恢复）：只统计当前档位下的反代源
    const summary = (typeof AdminSourcesDetail !== 'undefined')
      ? AdminSourcesDetail.summary(srcs) : '';
    const tabs = TIER_TABS.map(([v, label]) =>
      '<button type="button" class="src-tab' + (tierFilter === v ? ' is-on' : '')
      + '" role="tab" aria-selected="' + (tierFilter === v) + '"'
      + ' data-tier="' + v + '">' + label
      + '<span class="src-tab-n">' + (counts[v] || 0) + '</span></button>').join('');
    host.innerHTML = `
      <div class="view-head">
        <h2>API 源列表</h2>
        <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;">
          <span class="muted">启用 ${onN} · 停用 ${offN}</span>
          <button class="btn primary" id="src-add" style="margin-left:6px;">＋ 新增</button>
        </div>
      </div>
      <div class="card">
        <div class="src-tabs" role="tablist">${tabs}</div>
        <div class="src-sortbar">
          <label for="src-sort">排序</label>
          <select id="src-sort">${SORT_OPTS.map(([v, t]) =>
            '<option value="' + v + '"' + (sortMode === v ? ' selected' : '') + '>' + t + '</option>').join('')}</select>
          <span class="muted" style="font-size:12px;">共 ${srcs.length} 个源${totalN ? ' / 全部 ' + totalN : ''}</span>
        </div>
        ${summary}
        <table class="src-table">${COLGROUP}<thead>${HEAD}</thead><tbody>${rows}</tbody></table>
      </div>
      <div id="src-probe-slot"></div>
    `;
    view.querySelectorAll('.src-tab').forEach(b => b.addEventListener('click', () => {
      tierFilter = b.dataset.tier; renderList();
    }));
    const sortSel = document.getElementById('src-sort');
    if (sortSel) sortSel.addEventListener('change', () => { sortMode = sortSel.value; renderList(); });

    if (typeof AdminSourcesActions !== 'undefined') {
      AdminSourcesActions.bind(view, srcs, loadSources);
    }
    // 协议自检面板（原反代渠道页底部那块）挂到本页底部
    if (typeof AdminSourcesProbe !== 'undefined') {
      AdminSourcesProbe.mount(document.getElementById('src-probe-slot'), loadSources);
    }
  }

  loadSources();
})();
