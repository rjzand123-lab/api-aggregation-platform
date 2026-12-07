/* ============================================================
   管理后台 · API源（admin/sources.html）
   职责：列出**全部**源（普通接口 + 反代渠道）→ 四个档位 TAB 过滤 → 排序 →
         新增/编辑/启停/克隆/测试/查余额/删除，以及反代源的折叠明细交互。

   ## 2026-12-07：反代渠道页并入本页

   需求原话：「把反代的那几条渠道合并进 API源列表，反代渠道那一个页面
   就可以移除掉了」。

   合并后：
     · 本页不再过滤 is_relay，反代源按自己的 tier 落在四个档位 TAB 里
     · 新增按钮打开统一弹窗，弹窗顶部两个 TAB 切换「普通接口 / 反代渠道」
     · 反代源的账号/积分明细在主行下方折叠，点「模型」格展开
     · 协议自检折叠面板挪到本页底部（见 admin-sources-probe.js）

   依赖：common.js、api.js、admin-common.js、source-modal-*.js（弹窗）、
         admin-sources-row.js（行渲染）、admin-sources-detail.js（反代明细）、
         admin-sources-probe.js（协议自检）、admin-relay-accounts.js（签到交互）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;

  const HEAD = '<tr><th>优先级</th><th>名称 / 协议</th><th>分类</th><th>上游URL</th><th>密钥</th><th>模型</th><th>累计</th><th>状态</th><th>操作</th></tr>';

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
    try { d = await Api.call('/api/admin.php?route=sources'); } catch (e) { return apiErr(e); }
    // 2026-12-07：不再过滤 is_relay——反代渠道已并入本页
    allSrcs = (d.sources || []);
    renderList();
  }

  /** 渲染列表（含等级 TAB 与排序）。切换 TAB / 排序只重渲染，不重新请求后端 */
  function renderList() {
    const srcs = filtered();
    const onN = srcs.filter(s => +s.status).length;
    const offN = srcs.length - onN;
    const totalN = allSrcs.length;
    const counts = tierCounts();
    const rows = srcs.length ? srcs.map(window.AdminSourcesRow.rowHtml).join('')
      : (totalN
        ? '<tr><td colspan="9" class="empty">该等级下还没有源</td></tr>'
        : '<tr><td colspan="9" class="empty">还没有源，点右上角「＋ 新增」添加</td></tr>');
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
        <table>${HEAD}<tbody>${rows}</tbody></table>
      </div>
      <div id="src-probe-slot"></div>
    `;
    view.querySelectorAll('.src-tab').forEach(b => b.addEventListener('click', () => {
      tierFilter = b.dataset.tier; renderList();
    }));
    const sortSel = document.getElementById('src-sort');
    if (sortSel) sortSel.addEventListener('change', () => { sortMode = sortSel.value; renderList(); });

    bindRows(srcs);
    // 协议自检面板（原反代渠道页底部那块）挂到本页底部
    if (typeof AdminSourcesProbe !== 'undefined') {
      AdminSourcesProbe.mount(document.getElementById('src-probe-slot'), loadSources);
    }
  }

  /** 行内交互：编辑/克隆/测试/检查/查余额/删除 + 折叠明细 */
  function bindRows(srcs) {
    // 上游URL / 模型列表：默认截断为一行，点击单元格展开/收起
    view.querySelectorAll('.cell-fold').forEach(td => td.addEventListener('click', () => {
      td.classList.toggle('fold-open');
    }));

    // 反代明细行展开：点带 data-ex 的格子（模型格）切换下一行。
    // 与反代渠道页同一套判据：closest('tr') 对 td/button 都成立。
    view.querySelectorAll('[data-ex]').forEach(cell => cell.addEventListener('click', () => {
      const det = cell.closest('tr').nextElementSibling;
      if (det && det.hasAttribute('data-detail')) {
        det.style.display = det.style.display === 'none' ? '' : 'none';
      }
    }));

    view.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = btn.dataset.id;
      const s = srcs.find(x => String(x.id) === String(id));
      if (act === 'edit') openSourceModal(s);
      else if (act === 'test' || act === 'balance') sourceProbe(act, id);
      else if (act === 'health') SourceHealth.open(id);
      else if (act === 'clone') {
        App.confirmDialog('确认克隆该源？副本将停用，名称追加「(副本)」，密钥一并复制。', () => {
          Api.call('/api/admin.php?route=source_clone', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已克隆，副本默认停用'); loadSources(); }).catch(apiErr);
        });
      }
      else if (act === 'delete') {
        App.confirmDialog('确认删除该源？（其全部密钥一并删除，此操作不可恢复）', () => {
          Api.call('/api/admin.php?route=source_delete', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已删除'); loadSources(); }).catch(apiErr);
        });
      }
    }));

    // 状态徽标：点击直接切换启用/停用
    // 后端按传入 status 写库，缺字段时 boolToIntVal 返回 0（永远停用），必须显式下发取反后的目标值
    view.querySelectorAll('.src-status').forEach(b => b.addEventListener('click', () => {
      const cur = srcs.find(x => String(x.id) === String(b.dataset.id)) || {};
      const next = +cur.status ? 0 : 1;
      Api.call('/api/admin.php?route=source_toggle', { method: 'POST', body: { id: b.dataset.id, status: next }, csrf: true })
        .then(() => { App.flash('已切换'); loadSources(); }).catch(apiErr);
    }));

    document.getElementById('src-add').addEventListener('click', () => openSourceModal(null));

    // 反代账号块的签到/刷新积分按钮（重绘后重新挂，事件委托在容器上）
    if (typeof RelayAccounts !== 'undefined') RelayAccounts.bind(view, loadSources);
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

  /**
   * 打开统一新增/编辑弹窗
   *
   * src 为 null = 新增（弹窗顶部两个 TAB 可切换）；
   * src 有值 = 编辑（TAB 按该源类型自动选中并锁定，见 source-modal-picker.js）。
   */
  function openSourceModal(src) {
    if (typeof SourceModalPicker !== 'undefined') {
      SourceModalPicker.open({ src, isAdmin: true, onSaved: loadSources });
      return;
    }
    // 兜底：选择器未加载时按源类型直接开对应弹窗，保证仍能编辑
    if (src && src.is_relay && typeof SourceModalRelayEntry !== 'undefined') {
      SourceModalRelayEntry.open({ src, onSaved: loadSources });
    } else {
      SourceModalResource.open({ src, isAdmin: true, onSaved: loadSources });
    }
  }

  loadSources();
})();
