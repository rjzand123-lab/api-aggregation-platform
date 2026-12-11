/* ============================================================
   管理后台 · API源（admin/sources.html）
   职责：列出**全部**源（普通接口 + 反代渠道）→ 四个档位 TAB 过滤 → 排序 →
         渲染表格与汇总条。**点了之后调哪个接口在 admin-sources-actions.js**。

   ## 2026-12-07：反代渠道页并入本页

   需求原话：「把反代的那几条渠道合并进 API源列表，反代渠道那一个页面
   就可以移除掉了」。

   合并后：
     · 本页不再过滤 is_relay，反代源按自己的 tier 落在四个档位 TAB 里
     · 新增按钮打开统一弹窗，弹窗顶部两个 TAB 切换「普通接口 / 反代渠道」
     · 反代源的账号/积分在**主行**上直接可见，签到与模型明细折叠在下一行
     · 协议自检折叠面板挪到本页底部（见 admin-sources-probe.js）

   ## 2026-12-07 补充：信息不能比旧反代页少

   需求原话：「返代账号或者渠道，它就看着比单独的返代渠道页面里面的东西
   少了很多……最主要的积分你总得显示出来吧」。

   所以主表加回「账号」「积分」两列（普通源显示「—」），顶部恢复汇总条，
   WorkBuddy 恢复「一键续期」。内容全部复用旧反代页的渲染模块，不另写。

   依赖：common.js、api.js、admin-common.js、
         admin-sources-row.js（行渲染）、admin-sources-detail.js（反代明细 + 汇总）、
         admin-sources-actions.js（行内交互）、admin-sources-probe.js（协议自检）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');

  // 2026-12-07：加回「账号」「积分」两列（反代源有内容，普通源显示「—」）。
  // 合并时漏掉这两列，管理员看不到反代账号各自的积分，比旧反代页信息少。
  // 2026-12-09：加「预算量尺」列（实测字符/token vs 配置值）。
  // 起因：源 66 长期配 1.35 而实测 3.00，token 被放大 2.2 倍，10 万字符就被
  // 判超预算并裁掉上百条历史；而这个值后台**没有任何地方显示**，配错了无人察觉。
  // 现在偏差 >20% 直接标黄，鼠标悬停给出两个数和后果。
  // 列宽（2026-12-09 起两次调整，现在是 2026-12-11 版）：
  // 12 列在 table-layout:auto 下会把「优先级/分类/账号/积分」这些短列
  // 压成一条缝，而操作列因为按钮多反而抢走大半宽度。
  // 上一版给每列 min-width，结果总宽 2026px，电脑全屏也必然横向滚动。
  // 现在改成 colgroup 比例 + fixed 布局，样式见 admin-sources-table.css。
  // 列宽（2026-12-11）：由 <colgroup> 给出比例，配合 table-layout:fixed。
  // 为什么用 colgroup 而不是每列 min-width：min-width 是「下限」，窗口一窄
  // 就把表格顶宽到超过屏幕（上一版 12 列合计 2026px，全屏也要横向拖）。
  // 比例宽度 + 最小总宽（随字号算）才能做到「宽屏填满、窄屏内部滚动」。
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

  // —— 等级 TAB（2026-12-04 从下拉改为标签页）——
  //
  // 档位取值与后端 app.TierName 一致：0=初级 1=中级 2=高级 3=最高
  // （历史值 4=反代渠道，2026-12-03 起并入最高档，迁移会改写，
  //  迁移窗口内仍可能读到，筛「最高」时一并算上）。
  //
  // 2026-12-07：标签文案去掉「（免费）」——需求方要求把「免费」字样从
  // 管理端与用户端一并移除，档位就叫初级。
  let allSrcs = [];
  let tierFilter = '0';
  let sortMode = 'priority-asc';

  const TIER_TABS = [
    ['0', '初级'],
    ['1', '中级'],
    ['2', '高级'],
    ['3', '最高'],
  ];

  const SORT_OPTS = [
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
    switch (sortMode) {
      case 'priority-desc':
        return list.slice().sort((a, b) => -byPriority(a, b));
      case 'status-asc':
        return list.slice().sort((a, b) => (+b.status ? 1 : 0) - (+a.status ? 1 : 0)
          || byPriority(a, b));
      case 'status-desc':
        return list.slice().sort((a, b) => (+a.status ? 1 : 0) - (+b.status ? 1 : 0)
          || byPriority(a, b));
      default:
        return list.slice().sort(byPriority);
    }
  }

  /** 每个 TAB 上的源数（不随当前 TAB 变化，一次算清） */
  function tierCounts() {
    const out = {};
    TIER_TABS.forEach(([v]) => { out[v] = allSrcs.filter(s => inTier(s, v)).length; });
    return out;
  }

  async function loadSources() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin?route=sources'); } catch (e) { return AdminCommon.apiErr(e); }
    // 2026-12-07：不再过滤 is_relay——反代渠道已并入本页
    allSrcs = (d.sources || []);
    renderList();
  }

  /** 渲染列表（含等级 TAB 与排序）。切换 TAB / 排序只重渲染，不重新请求后端 */
  function renderList() {
    // 重绘会移除账号格，先关闭挂在 body 上的账号浮层，避免残留旧内容
    if (window.AdminSourcesActions && AdminSourcesActions.closeAccPop) AdminSourcesActions.closeAccPop();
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
    view.innerHTML = `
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
