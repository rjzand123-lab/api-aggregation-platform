/* ============================================================
   管理后台 · 费率规则 — 「套用已有定价」弹窗
   本文件从 admin-prices.js 拆出，原文件超 200 行硬上限。
   职责：建弹窗骨架（模板下拉 / 源下拉 / 模型列表 / 保存），
         列表渲染与勾选交互委托 admin-prices-apply-list.js。
   对外接口：window.PriceApply.open({groups, priceSources, onSaved})
   依赖：common.js（App.modal/App.esc/App.flash）、api.js、
         admin-prices-render.js（PriceRender）、admin-prices-apply-list.js
   ============================================================ */
'use strict';

window.PriceApply = (() => {
  const P = () => window.PriceRender;

  /**
   * 套用已有定价（重做 2026-11-22）
   *
   * 用户原话：不该"选完上游源之后还要我自己猜哪个模型是哪个"。
   * 现在的流程：
   *   ① 选价格模板（要套用的那组价）
   *   ② 选上游源 → 立刻列出**该源下的全部模型**，并显示每个模型的
   *      别名（同一物理模型在各源名字不同，别名是唯一的"同一个模型"线索）
   *   ③ 勾选要套用这批模型的条目 → 套用
   * 列表里同时给出：
   *     真名（源内模型名）、别名（若有，荧光标注）、当前已配价格（若有）
   * 这样用户不用记模型名，看着源和别名就能直接勾。
   *
   * @param ctx {groups, priceSources, onSaved}
   */
  function open(ctx) {
    const groups = ctx.groups || [];
    const priceSources = ctx.priceSources || [];
    if (!groups.length) { App.flash('还没有任何价格模板可套用', true); return; }
    if (!priceSources.length) { App.flash('没有可用的上游源', true); return; }

    // 模板下拉：把价格摘要写清楚，选的时候就能看出是哪组价
    const tplOpts = groups.map((g, i) => {
      const scope = g.source_id === null ? '全站' : ('源：' + (g.source_name || ('#' + g.source_id)));
      // 用「名字」标识模板：同价的两组靠名字才能区分
      return `<option value="${i}">${App.esc(P().groupName(g))} · ${App.esc(scope)} · ${App.esc(P().summary(g))}（${g.models.length} 个）</option>`;
    }).join('');

    const close = App.modal(`
      <div class="modal" style="max-width:820px;">
        <button class="modal-close" data-close>×</button>
        <h3>套用已有定价模板</h3>
        <p class="modal-sub">
          先选要套用的<strong>价格模板</strong>，再选<strong>上游源</strong>，
          下方会列出该源的全部模型（含别名），勾选即可套用同一套价格。
        </p>

        <label>① 价格模板</label>
        <select id="ap-tpl">${tplOpts}</select>
        <p class="hint" id="ap-tpl-info" style="margin:6px 0 12px;"></p>

        <label>② 上游源</label>
        <select id="ap-src">
          ${priceSources.map(s => `<option value="${s.id}">${App.esc(s.name)}（${s.models.length} 个模型）</option>`).join('')}
        </select>

        <label style="margin-top:12px;">③ 勾选要套用该价格的模型</label>
        <div class="pm-tools">
          <input type="text" id="ap-search" placeholder="搜索模型名或别名…">
          <button type="button" class="btn ghost sm" id="ap-all">全选</button>
          <button type="button" class="btn ghost sm" id="ap-none">清空</button>
          <span class="pm-count" id="ap-count"></span>
        </div>
        <div class="pm-list" id="ap-list"></div>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="ap-save">套用到选中的模型</button>
        </div>
      </div>`, false);

    const tplSel = document.getElementById('ap-tpl');
    const srcSel = document.getElementById('ap-src');
    const listEl = document.getElementById('ap-list');
    const infoEl = document.getElementById('ap-tpl-info');

    /** 当前模板对应的组 */
    const curGroup = () => groups[+tplSel.value];
    /** 当前选中的源 */
    const curSrc = () => priceSources.find(s => s.id === +srcSel.value);

    /** 某模型当前挂在哪组价上（用于提示"已有价格将被覆盖"） */
    const priceOf = (model) => {
      for (const g of groups) {
        if (g.models.some(m => m.model === model)) {
          // 显示组名（能看出"属于哪个价格表"），没有名字时退回价格
          return g.name ? g.name : P().summary(g);
        }
      }
      return '';
    };

    const refreshInfo = () => {
      const g = curGroup();
      infoEl.innerHTML = g
        ? `将使用：<b>${App.esc(P().groupName(g))}</b>（<span class="mono">${App.esc(P().summary(g))}</span>）` +
          (g.input_price_offpeak !== null
            ? ` · 空闲 <b>${App.esc(P().offpeak(g).replace(/<[^>]+>/g, ''))}</b>`
            : ' · 不分峰谷')
        : '';
    };

    const list = PriceApplyList.create({
      listEl,
      countEl: document.getElementById('ap-count'),
      searchEl: document.getElementById('ap-search'),
      allBtn: document.getElementById('ap-all'),
      noneBtn: document.getElementById('ap-none'),
      getSrc: curSrc,
      getTpl: curGroup,
      priceOf,
    });

    tplSel.addEventListener('change', () => { refreshInfo(); list.render(); });
    srcSel.addEventListener('change', list.render);
    refreshInfo();
    list.render();

    document.getElementById('ap-save').addEventListener('click', async () => {
      const tpl = curGroup();
      const src = curSrc();
      const picked = Array.from(listEl.querySelectorAll('input:checked:not(:disabled)')).map(b => b.value);
      if (!picked.length) { App.flash('至少勾选一个要套用的模型', true); return; }

      // 套用 = 把这些模型挂到模板价上。
      // 范围用模板自己的范围（全站模板 → 全站价；源模板 → 该源专属价），
      // 而不是"用户刚选的那个源"，否则会把全站价写成源专属价。
      const merged = Array.from(new Set(tpl.models.map(m => m.model).concat(picked)));
      try {
        await Api.call('/api/admin.php?route=price_group_save', {
          method: 'POST', csrf: true,
          body: {
            source_id: tpl.source_id === null ? 0 : tpl.source_id,
            models: merged,
            input_price: tpl.input_price, output_price: tpl.output_price, cached_price: tpl.cached_price,
            input_price_offpeak: tpl.input_price_offpeak === null ? '' : tpl.input_price_offpeak,
            output_price_offpeak: tpl.output_price_offpeak === null ? '' : tpl.output_price_offpeak,
            cached_price_offpeak: tpl.cached_price_offpeak === null ? '' : tpl.cached_price_offpeak,
            enabled: tpl.enabled ? 1 : 0,
            remark: (tpl.models.find(m => m.remark) || {}).remark || '',
          },
        });
        close();
        App.flash('已套用：' + picked.length + ' 个模型并入该价格模板（来源：' + (src ? src.name : '') + '）');
        if (ctx.onSaved) ctx.onSaved();
      } catch (e) { App.flash(e.message, true); }
    });
  }

  return { open };
})();
