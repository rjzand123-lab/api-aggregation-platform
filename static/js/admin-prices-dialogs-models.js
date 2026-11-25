/* ============================================================
   管理后台 · 费率规则 — 「管理模型」弹窗的候选列表
   本文件从 admin-prices-dialogs.js 拆出，原文件超 200 行硬上限。
   职责：manageModels 弹窗里那一列可勾选模型——单行 HTML、可见性筛选、
         孤儿模型提示、勾选计数、全选/清空。
   依赖：admin-prices-render.js（PriceRender，延迟取用）
   ============================================================ */
'use strict';

window.PriceModelList = (() => {
  const T = App.esc;
  const P = () => window.PriceRender;

  /**
   * 创建列表控制器
   * @param cfg {items, sel, orphans, listEl, countEl, searchEl, filterEl, pricedOf}
   *   items    摊平后的候选条目（见 PriceDialogUtil.flattenSources）
   *   sel      已勾选模型名的 Set（调用方持有，保存时直接读）
   *   orphans  只存在于目录、无源支持的模型名
   *   pricedOf 某模型当前挂在哪张表
   */
  function create(cfg) {
    const { items, sel, orphans, listEl, countEl, searchEl, filterEl, pricedOf } = cfg;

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

    /** 全选 / 清空：只作用于当前可见行 */
    const bulk = on => {
      listEl.querySelectorAll('.pm-item').forEach(el => {
        if (el.style.display === 'none') return;
        el.querySelector('input').checked = on;
        if (on) sel.add(el.dataset.model); else sel.delete(el.dataset.model);
        el.classList.toggle('is-on', on);
      });
      render();
    };

    return { render, selectAll: () => bulk(true), clearAll: () => bulk(false) };
  }

  return { create };
})();
