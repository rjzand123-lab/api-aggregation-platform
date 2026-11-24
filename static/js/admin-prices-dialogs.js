/* ============================================================
   管理后台 · 费率规则 — 弹窗
   两个弹窗：
     1. editPrice  改一组的价格（金额 + 峰谷 + 启用）
     2. manageModels 勾选这一组包含哪些模型（核心：同价模型一起勾，不用逐个填金额）
   依赖：App.modal / App.esc / App.flash、api.js、admin-prices-render.js
   ============================================================ */
'use strict';

window.PriceDialog = (() => {
  const T = App.esc;
  const P = () => window.PriceRender;

  /**
   * 把 sources 结构摊平成「可勾选条目」列表。
   *
   * 每个条目带：模型真名、别名、所属源（名/状态）、是否已在当前价格组。
   * 这是修「搜 deeps 出现一堆没见过的 ID」的核心：
   *   条目必须能说清"这个模型来自哪个源、那个源是否启用"，
   *   否则用户根本判断不了该不该给它配价。
   */
  function flattenSources(sources) {
    const out = [];
    (sources || []).forEach(src => {
      (src.models || []).forEach(m => {
        out.push({
          model: m.model,
          alias: m.alias || '',
          sourceId: src.id,
          sourceName: src.name,
          sourceEnabled: +src.status === 1,
        });
      });
    });
    // 同一模型可能被多个源提供：按模型名分组，便于展示"多源"
    const byModel = new Map();
    out.forEach(it => {
      if (!byModel.has(it.model)) byModel.set(it.model, []);
      byModel.get(it.model).push(it);
    });
    return Array.from(byModel.entries()).map(([model, list]) => ({
      model,
      alias: list.find(x => x.alias)?.alias || '',
      srcs: list,
      anyEnabled: list.some(x => x.sourceEnabled),
    }));
  }

  /**
   * 管理模型：勾选本组包含哪些模型
   *
   * @param group 价格组（来自 PriceGroups.build）
   * @param opts  {sources, catalog, allModels, onSaved}
   *   sources  按源组织的模型（含 alias / status），优先用它
   *   catalog  没有任何源支持的目录模型（默认不展示）
   */
  function manageModels(group, opts) {
    const g = group;
    const cur = g.models.map(m => m.model).filter(m => m !== '*');
    const hasWild = g.models.some(m => m.model === '*');
    const items = flattenSources(opts.sources);
    const orphans = opts.catalog || [];

    // 当前组里的模型若不在任何源清单里（历史数据 / 源已删），必须补进候选，
    // 否则一保存就被当成"取消勾选"删掉。
    const known = new Set(items.map(x => x.model));
    cur.forEach(m => {
      if (!known.has(m)) {
        items.push({ model: m, alias: '', srcs: [], anyEnabled: false, legacy: true });
        known.add(m);
      }
    });
    items.sort((a, b) => a.model.localeCompare(b.model));

    const close = App.modal(`
      <div class="modal" style="max-width:780px;">
        <button class="modal-close" data-close>×</button>
        <h3>管理「${T(P().groupName(g))}」的模型</h3>
        <p class="modal-sub" style="margin-bottom:4px;">
          价格：<span class="mono">${T(P().summary(g))}</span> · 当前 ${cur.length} 个模型
        </p>
        <p class="modal-sub">
          勾选 = 让这些模型使用本组定价；取消勾选 = 从本组移除（回到默认价）。
          ${hasWild ? '<br><b>本组含通配规则「*」，它不受勾选影响，会始终保留。</b>' : ''}
        </p>

        <div class="pm-tools">
          <input type="text" id="pm-search" placeholder="搜索模型名 / 别名 / 上游源…">
          <select id="pm-filter" title="按上游源启用状态筛选">
            <option value="all">全部源</option>
            <option value="on">仅启用源</option>
            <option value="off">仅停用源</option>
            <option value="priced">仅已配价</option>
            <option value="unpriced">仅未配价</option>
          </select>
          <button type="button" class="btn ghost sm" id="pm-all">全选可见</button>
          <button type="button" class="btn ghost sm" id="pm-none">清空可见</button>
          <span class="pm-count" id="pm-count"></span>
        </div>
        <div class="pm-list" id="pm-list"></div>
        <p class="hint" id="pm-orphan-tip" style="margin:8px 0 0;display:none;"></p>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="pm-save">保存勾选</button>
        </div>
      </div>`, false);

    const listEl = document.getElementById('pm-list');
    const countEl = document.getElementById('pm-count');
    const searchEl = document.getElementById('pm-search');
    const filterEl = document.getElementById('pm-filter');
    const sel = new Set(cur);

    /** 某条目当前是否已配价、配在哪张表（需要 groups 上下文，由外层注入） */
    const pricedOf = opts.priceOf || (() => '');

    /** 渲染一行 */
    const rowHtml = it => {
      const on = sel.has(it.model);
      const srcTags = it.legacy
        ? '<span class="pm-src pm-src-legacy" title="该模型不在任何上游源的模型列表里（源可能已删除）">源已无</span>'
        : it.srcs.map(x =>
            `<span class="pm-src${x.sourceEnabled ? '' : ' pm-src-off'}"
                   title="${x.sourceEnabled ? '上游源：' : '上游源（已停用）：'}${T(x.sourceName)}">${T(x.sourceName)}${x.sourceEnabled ? '' : ' (停用)'}</span>`
          ).join('');
      const aliasTag = it.alias
        ? `<span class="pm-alias" title="对外别名：客户端用这个名字请求">别名 ${T(it.alias)}</span>`
        : '';
      const price = pricedOf(it.model);
      const priceTag = price
        ? `<span class="pm-cur" title="当前所属价格表，套用后会改到本组">${T(price)}</span>`
        : '<span class="pm-cur pm-cur-none">未配价</span>';
      const editPrice = P().price(it.editPrice || 0);
      return `
        <label class="pm-item${on ? ' is-on' : ''}" data-model="${T(it.model)}"
               data-kw="${T((it.model + ' ' + it.alias + ' ' + it.srcs.map(x => x.sourceName).join(' ')).toLowerCase())}"
               data-en="${it.anyEnabled ? 1 : 0}" data-priced="${price ? 1 : 0}">
          <input type="checkbox" value="${T(it.model)}" ${on ? 'checked' : ''}>
          <span class="pm-name">${T(it.model)}</span>
          ${aliasTag}
          <span class="pm-srcs">${srcTags}</span>
          ${priceTag}
        </label>`;
    };

    const render = () => {
      const kw = searchEl.value.trim().toLowerCase();
      const mode = filterEl.value;
      let shown = 0;
      listEl.innerHTML = items.map(it => {
        const priced = !!pricedOf(it.model);
        let vis = true;
        if (kw) vis = (it.model + ' ' + it.alias + ' ' + it.srcs.map(x => x.sourceName).join(' ')).toLowerCase().includes(kw);
        if (vis) {
          if (mode === 'on') vis = it.anyEnabled;
          else if (mode === 'off') vis = !it.anyEnabled && !it.legacy;
          else if (mode === 'priced') vis = priced;
          else if (mode === 'unpriced') vis = !priced;
        }
        if (vis) shown++;
        const html = rowHtml(it);
        return vis ? html : html.replace('class="pm-item', 'class="pm-item" style="display:none" data-x="1');
      }).join('') || '<p class="empty">没有匹配的模型</p>';

      // 孤儿模型提示：不塞进列表（它们配了价也没有源能跑），只给一句说明
      const tip = document.getElementById('pm-orphan-tip');
      if (orphans.length && !kw) {
        tip.style.display = 'block';
        tip.innerHTML = `另有 <b>${orphans.length}</b> 个模型只存在于模型目录、没有任何上游源支持`
          + `（如 <span class="mono">${T(orphans.slice(0, 3).join('、'))}</span>${orphans.length > 3 ? '…' : ''}），`
          + `已隐藏——它们配了价也不会被路由到。`;
      } else if (orphans.length && kw) {
        // 搜索时若孤儿模型命中关键词，明确告知"为什么不显示"
        const hit = orphans.filter(o => o.toLowerCase().includes(kw));
        if (hit.length) {
          tip.style.display = 'block';
          tip.innerHTML = `匹配到 <b>${hit.length}</b> 个目录中的模型（<span class="mono">${T(hit.slice(0, 3).join('、'))}</span>${hit.length > 3 ? '…' : ''}），但它们没有任何上游源支持，已隐藏。`;
        } else tip.style.display = 'none';
      } else tip.style.display = 'none';

      const onCount = Array.from(sel).length;
      countEl.textContent = `可见 ${shown} / ${items.length} · 已选 ${onCount}`;
    };

    listEl.addEventListener('change', e => {
      if (e.target.type !== 'checkbox') return;
      const m = e.target.value;
      if (e.target.checked) sel.add(m); else sel.delete(m);
      e.target.closest('.pm-item').classList.toggle('is-on', e.target.checked);
      render();
    });
    searchEl.addEventListener('input', render);
    filterEl.addEventListener('change', render);
    document.getElementById('pm-all').addEventListener('click', () => {
      listEl.querySelectorAll('.pm-item').forEach(el => {
        if (el.style.display === 'none') return;
        el.querySelector('input').checked = true;
        sel.add(el.dataset.model);
        el.classList.add('is-on');
      });
      render();
    });
    document.getElementById('pm-none').addEventListener('click', () => {
      listEl.querySelectorAll('.pm-item').forEach(el => {
        if (el.style.display === 'none') return;
        el.querySelector('input').checked = false;
        sel.delete(el.dataset.model);
        el.classList.remove('is-on');
      });
      render();
    });
    render();

    document.getElementById('pm-save').addEventListener('click', async () => {
      const models = Array.from(sel);
      if (!models.length && hasWild) { App.flash('本组只剩通配规则，模型不能全清空', true); return; }
      if (!models.length) { App.flash('至少要勾选一个模型；不需要这组就点「删除整组」', true); return; }
      try {
        await Api.call('/api/admin.php?route=price_group_save', {
          method: 'POST', csrf: true,
          body: {
            source_id: g.source_id === null ? 0 : g.source_id,
            models,
            input_price: g.input_price, output_price: g.output_price, cached_price: g.cached_price,
            input_price_offpeak: g.input_price_offpeak === null ? '' : g.input_price_offpeak,
            output_price_offpeak: g.output_price_offpeak === null ? '' : g.output_price_offpeak,
            cached_price_offpeak: g.cached_price_offpeak === null ? '' : g.cached_price_offpeak,
            enabled: g.enabled ? 1 : 0,
            remark: g.name || '',
          },
        });
        close();
        App.flash('已保存，' + models.length + ' 个模型使用本组定价');
        if (opts.onSaved) opts.onSaved();
      } catch (e) { App.flash(e.message, true); }
    });
  }

  /**
   * 改价格：改一组的金额（整组生效）
   * @param group 价格组
   * @param opts  {onSaved}
   */
  function editPrice(group, opts) {
    const g = group;
    const v = s => (s === undefined || s === null) ? '' : s;
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>修改整组价格</h3>
        <p class="modal-sub">
          本组共 ${g.models.length} 个模型，保存后整组一起改。单价单位：元 / 每百万 token。
          空闲时段留空 = 不分峰谷。
        </p>
        <form id="pg-form">
          <!-- 浮动标签：input 在前、label 紧随其后，placeholder 必须是一个空格 -->
          <div class="ff">
            <input type="text" value="${g.source_id === null ? '全站默认' : T(g.source_name || ('源#' + g.source_id))}" disabled placeholder=" ">
            <label>范围</label>
          </div>
          <div class="ff">
            <input type="number" name="input_price" step="0.01" min="0" value="${v(g.input_price)}" placeholder=" ">
            <label>输入单价</label>
          </div>
          <div class="ff">
            <input type="number" name="output_price" step="0.01" min="0" value="${v(g.output_price)}" placeholder=" ">
            <label>输出单价</label>
          </div>
          <div class="ff">
            <input type="number" name="cached_price" step="0.01" min="0" value="${v(g.cached_price)}" placeholder=" ">
            <label>缓存命中单价</label>
          </div>
          <div class="ff-row">
            <div class="ff">
              <input type="number" name="input_price_offpeak" step="0.01" min="0" value="${v(g.input_price_offpeak)}" placeholder=" ">
              <label>空闲输入</label>
            </div>
            <div class="ff">
              <input type="number" name="output_price_offpeak" step="0.01" min="0" value="${v(g.output_price_offpeak)}" placeholder=" ">
              <label>空闲输出</label>
            </div>
            <div class="ff">
              <input type="number" name="cached_price_offpeak" step="0.01" min="0" value="${v(g.cached_price_offpeak)}" placeholder=" ">
              <label>空闲缓存命中</label>
            </div>
          </div>
          <p class="ff-hint">空闲时段：留空 = 不分峰谷</p>
          <div class="ff">
            <input type="text" name="remark" maxlength="100" value="${T(g.name || '')}" placeholder=" ">
            <label>价格表名称</label>
          </div>
          <p class="ff-hint">给人看的标签，不影响金额。如：DeepSeek 官方价</p>
          <label style="margin-top:10px;"><input type="checkbox" name="enabled" ${g.enabled ? 'checked' : ''}>启用</label>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存整组</button>
          </div>
        </form>
      </div>`, false);

    document.getElementById('pg-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      const models = g.models.map(m => m.model).filter(m => m !== '*');
      try {
        await Api.call('/api/admin.php?route=price_group_save', {
          method: 'POST', csrf: true,
          body: {
            source_id: g.source_id === null ? 0 : g.source_id,
            models: models.length ? models : g.models.map(m => m.model),
            input_price: +f.input_price.value,
            output_price: +f.output_price.value,
            cached_price: +f.cached_price.value,
            input_price_offpeak: f.input_price_offpeak.value === '' ? '' : +f.input_price_offpeak.value,
            output_price_offpeak: f.output_price_offpeak.value === '' ? '' : +f.output_price_offpeak.value,
            cached_price_offpeak: f.cached_price_offpeak.value === '' ? '' : +f.cached_price_offpeak.value,
            enabled: f.enabled.checked ? 1 : 0,
            remark: f.remark.value.trim(),
          },
        });
        close(); App.flash('已保存整组价格');
        if (opts.onSaved) opts.onSaved();
      } catch (e) { App.flash(e.message, true); }
    });
  }

  /**
   * 改名：给这个价格表起个名字（存 remark 列，同组各行写同一个值）
   *
   * 为什么需要：同价的两个组如果只显示「入 1 / 出 2 / 缓 0.1」，
   * 名字完全一样，用户无从分辨哪个是哪个；弹窗标题更没法读。
   * @param group 价格组
   * @param opts  {onSaved}
   */
  function rename(group, opts) {
    const g = group;
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>给这个价格表改名</h3>
        <p class="modal-sub">
          当前价格：<span class="mono">${T(P().summary(g))}</span> · ${g.models.length} 个模型。
          名字只是给人看的标签，不影响计费金额。
        </p>
        <form id="rn-form">
          <label>名称</label>
          <input type="text" name="name" maxlength="100"
                 value="${T(g.name || '')}"
                 placeholder="如：DeepSeek 官方价 / 免费模型价 / 高价模型" autofocus>
          <p class="hint">留空 = 恢复为「未命名（全站）」。同组所有模型共用这个名字。</p>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存名称</button>
          </div>
        </form>
      </div>`, false);

    document.getElementById('rn-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const name = ev.target.name.value.trim();
      const models = g.models.map(m => m.model).filter(m => m !== '*');
      try {
        await Api.call('/api/admin.php?route=price_group_save', {
          method: 'POST', csrf: true,
          body: {
            source_id: g.source_id === null ? 0 : g.source_id,
            models: models.length ? models : g.models.map(m => m.model),
            input_price: g.input_price, output_price: g.output_price, cached_price: g.cached_price,
            input_price_offpeak: g.input_price_offpeak === null ? '' : g.input_price_offpeak,
            output_price_offpeak: g.output_price_offpeak === null ? '' : g.output_price_offpeak,
            cached_price_offpeak: g.cached_price_offpeak === null ? '' : g.cached_price_offpeak,
            enabled: g.enabled ? 1 : 0,
            remark: name,
          },
        });
        close();
        App.flash(name ? '已命名为「' + name + '」' : '已清除名称');
        if (opts.onSaved) opts.onSaved();
      } catch (e) { App.flash(e.message, true); }
    });
    // 自动聚焦并选中，方便直接覆盖
    const inp = document.querySelector('#rn-form input[name="name"]');
    if (inp) { inp.focus(); inp.select(); }
  }

  return { manageModels, editPrice, rename };
})();
