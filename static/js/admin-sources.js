/* ============================================================
   管理后台 · API源（admin/sources.html）
   职责：只列「普通接口」源（反代渠道已迁至 admin/relay.html 统一管理），
         渲染单表 + 统计「启用 N · 停用 N」，保留原有的编辑/克隆/测试/查余额/删除交互。
   依赖：common.js、api.js、admin-common.js、source-modal-*.js（新增/编辑弹窗）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { tierBadge, apiErr } = AdminCommon;

  const HEAD = '<tr><th>优先级</th><th>名称</th><th>分类</th><th>上游URL</th><th>密钥</th><th>模型</th><th>累计</th><th>状态</th><th>操作</th></tr>';

  // —— 等级 TAB（2026-12-04 从下拉改为标签页）——
  //
  // 档位取值与后端 app.TierName 一致：0=初级 1=中级 2=高级 3=最高
  // （历史值 4=反代渠道，2026-12-03 起并入最高档，迁移会改写，
  //  迁移窗口内仍可能读到，筛「最高」时一并算上）。
  //
  // 为什么改 TAB 而不是保留下拉：四个档位是**并列的固定集合**，
  // 管理员切档位是高频动作（排查「某个等级为什么调不到模型」时要在
  // 四档之间来回看）。下拉每次要点两下且看不见当前档位的源数；
  // TAB 把「每档有几个源」直接摊在标签上，切档位是一次点击。
  //
  // 只做前端过滤（列表本就一次全量拉回），切档位不重新请求，
  // 也不影响「启用/停用」计数口径。
  let allSrcs = [];
  let tierFilter = '0';
  // 排序：priority-asc（默认，与后端选源顺序一致）/ priority-desc /
  //       status-asc（启用在前）/ status-desc（停用在前）
  //
  // 「按状态升序」的语义按需求方口径：**启用在前**，同一状态内再按
  // 优先级 1、2、3… 向下排。所以 status-asc = 启用优先 + 优先级升序。
  let sortMode = 'priority-asc';

  const TIER_TABS = [
    ['0', '初级（免费）'],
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
        // 启用在前；同状态内按优先级升序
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
    // 反代渠道（is_relay 由后端按 relay_protocols() 判定）统一在「反代渠道」页维护
    allSrcs = (d.sources || []).filter(s => !s.is_relay);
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
        : '<tr><td colspan="9" class="empty">还没有普通接口源，点右上角「＋ 新增源」添加</td></tr>');
    // TAB：分段控件（4 个并列档位，属模式切换）。
    // 每个标签带该档位的源数——管理员切档位是为了「看这一档有哪些源」，
    // 数量本身就是他要的第一条信息，藏在点开之后等于让他多切四次。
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
          <button class="btn primary" id="src-add" style="margin-left:6px;">＋ 新增源</button>
        </div>
      </div>
      <p class="muted" style="font-size:12.5px;margin-bottom:12px;line-height:1.7;">反代渠道已迁至「反代渠道」页统一管理 → <a href="relay.html">前往管理</a></p>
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
    `;
    view.querySelectorAll('.src-tab').forEach(b => b.addEventListener('click', () => {
      tierFilter = b.dataset.tier; renderList();
    }));
    const sortSel = document.getElementById('src-sort');
    if (sortSel) sortSel.addEventListener('change', () => { sortMode = sortSel.value; renderList(); });

    // 上游URL / 模型列表：默认截断为一行，点击单元格展开/收起
    view.querySelectorAll('.cell-fold').forEach(td => td.addEventListener('click', () => {
      td.classList.toggle('fold-open');
    }));

    view.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = btn.dataset.id;
      if (act === 'edit') { const s = srcs.find(x => x.id == id); openSourceModal(s); }
      else if (act === 'test' || act === 'balance') { sourceProbe(act, id); }
      else if (act === 'health') { SourceHealth.open(id); }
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
    // 后端按传入 status 写库，缺字段时 boolToIntVal 返回 0（永远停用），必须显式下发取反后的目标值
    view.querySelectorAll('.src-status').forEach(b => b.addEventListener('click', () => {
      const cur = srcs.find(x => String(x.id) === String(b.dataset.id)) || {};
      const next = +cur.status ? 0 : 1;
      Api.call('/api/admin.php?route=source_toggle', { method: 'POST', body: { id: b.dataset.id, status: next }, csrf: true })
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
    // 普通接口源专用弹窗（与反代渠道弹窗完全独立，见 source-modal-resource.js）
    SourceModalResource.open({ src, isAdmin: true, onSaved: loadSources });
  }

  loadSources();
})();