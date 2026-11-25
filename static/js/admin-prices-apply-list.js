/* ============================================================
   管理后台 · 费率规则 — 「套用已有定价」弹窗的模型列表
   本文件从 admin-prices.js 拆出，原文件超 200 行硬上限。
   职责：把当前选中上游源下的模型渲染成可勾选列表（含别名 / 现价 /
         已在本模板的锁定态），并绑定搜索、全选、清空、勾选计数。
   依赖：common.js（App.esc）
   ============================================================ */
'use strict';

window.PriceApplyList = (() => {

  /**
   * 创建列表控制器（弹窗内的 DOM 由 admin-prices-apply.js 建好后传进来）
   * @param cfg {listEl, countEl, searchEl, allBtn, noneBtn, getSrc, getTpl, priceOf}
   *   getSrc  取当前选中的源（含 models）
   *   getTpl  取当前价格模板组（已在模板里的模型要勾上并锁定）
   *   priceOf 某模型当前挂在哪组价上（用于提示"已有价格将被覆盖"）
   */
  function create(cfg) {
    const { listEl, countEl, searchEl, allBtn, noneBtn, getSrc, getTpl, priceOf } = cfg;

    const refreshCount = () => {
      const n = listEl.querySelectorAll('input:checked:not(:disabled)').length;
      countEl.textContent = '已选 ' + n + ' 个';
    };

    /** 重建模型列表：按当前选中的源展开 */
    const render = () => {
      const src = getSrc();
      const tpl = getTpl();
      if (!src) { listEl.innerHTML = '<p class="empty">该源没有模型</p>'; countEl.textContent = ''; return; }
      // 已在模板组里的模型：勾上并锁定（重复套用无意义，也避免误改）
      const inTpl = new Set((tpl ? tpl.models : []).map(m => m.model));

      listEl.innerHTML = src.models.map(m => {
        const locked = inTpl.has(m.model);
        const cur = priceOf(m.model);
        const aliasTag = m.alias
          ? `<span class="pm-alias" title="对外别名：客户端用这个名字请求">别名 ${App.esc(m.alias)}</span>`
          : '<span class="pm-alias pm-alias-none">无别名</span>';
        const priceTag = cur
          ? `<span class="pm-cur" title="该模型当前已有价格，套用后会被覆盖">现价 ${App.esc(cur)}</span>`
          : '<span class="pm-cur pm-cur-none">未配价</span>';
        return `
          <label class="pm-item${locked ? ' is-on' : ''}" data-model="${App.esc(m.model)}"
                 data-kw="${App.esc((m.model + ' ' + (m.alias || '')).toLowerCase())}">
            <input type="checkbox" value="${App.esc(m.model)}" ${locked ? 'checked disabled' : ''}>
            <span class="pm-name">${App.esc(m.model)}</span>
            ${aliasTag}
            ${priceTag}
            ${locked ? '<span class="badge sm on">已在此模板</span>' : ''}
          </label>`;
      }).join('') || '<p class="empty">该源没有模型</p>';
      refreshCount();
    };

    listEl.addEventListener('change', e => {
      if (e.target.type !== 'checkbox') return;
      e.target.closest('.pm-item').classList.toggle('is-on', e.target.checked);
      refreshCount();
    });
    searchEl.addEventListener('input', e => {
      const kw = e.target.value.trim().toLowerCase();
      listEl.querySelectorAll('.pm-item').forEach(el => {
        const hit = !kw || (el.dataset.kw || '').includes(kw);
        el.style.display = hit ? '' : 'none';
      });
    });
    allBtn.addEventListener('click', () => {
      listEl.querySelectorAll('.pm-item').forEach(el => {
        if (el.style.display === 'none') return;
        const cb = el.querySelector('input');
        if (cb.disabled) return;          // 已在本模板的不重复勾
        cb.checked = true;
        el.classList.add('is-on');
      });
      refreshCount();
    });
    noneBtn.addEventListener('click', () => {
      listEl.querySelectorAll('.pm-item').forEach(el => {
        if (el.style.display === 'none') return;
        const cb = el.querySelector('input');
        if (cb.disabled) return;
        cb.checked = false;
        el.classList.remove('is-on');
      });
      refreshCount();
    });

    return { render, refreshCount };
  }

  return { create };
})();
