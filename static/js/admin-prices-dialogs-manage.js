/* ============================================================
   管理后台 · 费率规则 — 「管理模型」弹窗
   本文件从 admin-prices-dialogs.js 拆出，原文件超 200 行硬上限。
   职责：manageModels 的弹窗骨架（候选模型整理、筛选工具条、保存提交）；
         列表渲染与勾选交互在 admin-prices-dialogs-models.js。
   依赖：admin-prices-render.js、admin-prices-dialog-util.js、
         admin-prices-dialogs-models.js
   ============================================================ */
'use strict';

window.PriceDialogManage = (() => {
  const T = App.esc;
  const P = () => window.PriceRender;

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
    const items = PriceDialogUtil.flattenSources(opts.sources);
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
    const sel = new Set(cur);

    /** 某条目当前是否已配价、配在哪张表（需要 groups 上下文，由外层注入） */
    const pricedOf = opts.priceOf || (() => '');

    const list = PriceModelList.create({
      items, sel, orphans, listEl,
      countEl: document.getElementById('pm-count'),
      searchEl: document.getElementById('pm-search'),
      filterEl: document.getElementById('pm-filter'),
      pricedOf,
    });

    document.getElementById('pm-all').addEventListener('click', list.selectAll);
    document.getElementById('pm-none').addEventListener('click', list.clearAll);
    list.render();

    document.getElementById('pm-save').addEventListener('click', async () => {
      const models = Array.from(sel);
      if (!models.length && hasWild) { App.flash('本组只剩通配规则，模型不能全清空', true); return; }
      if (!models.length) { App.flash('至少要勾选一个模型；不需要这组就点「删除整组」', true); return; }
      try {
        await Api.call('/api/admin.php?route=price_group_save', {
          method: 'POST', csrf: true,
          body: Object.assign(PriceDialogUtil.groupBody(g), {
            models,
            remark: g.name || '',
          }),
        });
        close();
        App.flash('已保存，' + models.length + ' 个模型使用本组定价');
        if (opts.onSaved) opts.onSaved();
      } catch (e) { App.flash(e.message, true); }
    });
  }

  return { manageModels };
})();
