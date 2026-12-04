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

  // 等级（档位）筛选状态：'' = 全部。档位取值与后端 app.TierName 一致：
  // 0=初级 1=中级 2=高级 3=最高 4=最高（反代渠道）。仅前端过滤（列表数据本就一次全量拉回），
  // 这样切档位不需要重新请求，也不会影响「启用/停用」计数口径。
  //
  // 2026-11-27：源档位只有 4 个等级（初级/中级/高级/最高），本页只列普通源，
  // 所以 3 与 4 合并为「最高」一项——分开列会出现两个同名选项，选哪个都看不出区别。
  let allSrcs = [];
  let tierFilter = '';

  const TIER_OPTS = [
    ['', '全部等级'],
    ['0', '初级'],
    ['1', '中级'],
    ['2', '高级'],
    ['3', '最高'],
  ];

  /** 按当前等级筛选过滤源列表 */
  function filtered() {
    if (tierFilter === '') return allSrcs;
    // 2026-12-03：反代不再是第五档，源档位只有 0..3。
    // 历史值 4 仍按「最高」显示（迁移会改写，但迁移前可能还有），
    // 所以筛「最高」时把 4 一并算上，避免迁移窗口内漏显示。
    return allSrcs.filter(s => {
      const t = +s.tier;
      return tierFilter === '3' ? (t === 3 || t === 4) : String(t) === tierFilter;
    });
  }

  /** 单行：普通源保留原有 Anthropic 标记（反代源不在此页展示） */
  function rowHtml(s) {
    let models = [];
    try { models = JSON.parse(s.models || '[]'); } catch (e) {}
    const keyN = (s.keys || []).filter(k => k.enabled).length;
    const visN = App.arr(s.vision_models).length;
    // 模块 F：别名表 {源内模型名: 对外别名}，用于在模型列标注「真名 → 别名」
    const aliases = App.jsonObj(s.model_aliases);
    // 模型后缀显示思考档位（来自 model_meta.effort_json），如 DeepSeek-V4-Flash[high/extra_high]
    const meta = (s && typeof s.model_meta === 'object') ? s.model_meta : {};
    const modelStr = models.map(id => {
      const eff = App.effortOpts(meta[id] && meta[id].effort_json);
      const base = eff.length ? id + '[' + eff.join('/') + ']' : id;
      const al = aliases[id];
      return al ? base + ' ⇄ ' + al : base;
    }).join(', ') + (visN ? ' 🖼' + visN : '');
    const proto = s.protocol === 'anthropic' ? ' <span class="badge sm mid">Anthropic</span>' : '';
    return `
      <tr>
        <td>${+s.priority}</td>
        <td><b>${T(s.name)}</b>${proto}</td>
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
          <button class="btn sm ghost" data-act="health" data-id="${s.id}" title="只读检查冷却原因与剩余时间">检查</button>
          ${(s.balance_url || '').trim() ? '<button class="btn sm ghost" data-act="balance" data-id="' + s.id + '">查余额</button>' : '<span class="btn sm ghost" style="opacity:.3;">—</span>'}
          <button class="btn sm danger" data-act="delete" data-id="${s.id}">删除</button>
        </div></td>
      </tr>`;
  }

  async function loadSources() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=sources'); } catch (e) { return apiErr(e); }
    // 反代渠道（is_relay 由后端按 relay_protocols() 判定）统一在「反代渠道」页维护
    allSrcs = (d.sources || []).filter(s => !s.is_relay);
    renderList();
  }

  /** 渲染列表（含等级筛选条）。切换筛选只重渲染，不重新请求后端 */
  function renderList() {
    const srcs = filtered();
    const onN = srcs.filter(s => +s.status).length;
    const offN = srcs.length - onN;
    const totalN = allSrcs.length;
    const rows = srcs.length ? srcs.map(rowHtml).join('')
      : (totalN
        ? '<tr><td colspan="9" class="empty">当前等级下没有源，换个等级或选「全部等级」</td></tr>'
        : '<tr><td colspan="9" class="empty">还没有普通接口源，点右上角「＋ 新增源」添加</td></tr>');
    view.innerHTML = `
      <div class="view-head">
        <h2>API 源列表</h2>
        <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;">
          <span class="muted">启用 ${onN} · 停用 ${offN}${tierFilter === '' ? '' : ' · 共 ' + totalN}</span>
          <button class="btn primary" id="src-add" style="margin-left:6px;">＋ 新增源</button>
        </div>
      </div>
      <p class="muted" style="font-size:12.5px;margin-bottom:12px;line-height:1.7;">反代渠道已迁至「反代渠道」页统一管理 → <a href="relay.html">前往管理</a></p>
      <div class="card">
        <div style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;margin-bottom:12px;">
          <div style="min-width:150px;"><label>等级筛选</label>
            <select id="src-tier-filter">${TIER_OPTS.map(([v, t]) =>
              '<option value="' + v + '"' + (tierFilter === v ? ' selected' : '') + '>' + t + '</option>').join('')}</select>
          </div>
        </div>
        <table>${HEAD}<tbody>${rows}</tbody></table>
      </div>
    `;
    const tierSel = document.getElementById('src-tier-filter');
    if (tierSel) tierSel.addEventListener('change', () => { tierFilter = tierSel.value; renderList(); });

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
