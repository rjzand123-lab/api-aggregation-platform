/* ============================================================
   「额度包参数」卡片渲染（admin-products-plan-params-render.js）

   字段顺序、分组、范围、默认值与说明均由 GET plan_params_settings 下发。
   这里不维护参数清单，避免后端调整后页面仍显示旧范围或旧风险文案。
   渲染只生成 HTML；请求与事件绑定在 -actions.js。
   ============================================================ */
'use strict';

const AdminProductsPlanParamsRender = (() => {
  function num(v) {
    if (v === null || v === undefined || String(v).trim() === '') return null;
    const n = Number(v);
    return Number.isFinite(n) ? n : null;
  }

  function rowHTML(f, defaults) {
    const key = App.esc(f.key);
    const id = 'plan-param-' + key;
    const value = num(f.value);
    const def = num(defaults[f.key]);
    const min = num(f.min);
    const max = num(f.max);
    const changed = def !== null && value !== null && value !== def;
    return `
      <div data-plan-row style="display:flex;gap:16px;align-items:flex-start;flex-wrap:wrap;padding:12px 0;border-top:1px solid var(--line);">
        <div style="flex:1 1 210px;min-width:0;">
          <label for="${id}">${App.esc(f.label)}</label>
          <span class="badge ${changed ? 'warn' : 'on'}" data-plan-badge>${changed ? '已改' : '默认'}</span>
        </div>
        <div style="flex:0 1 170px;">
          <input id="${id}" data-plan-input data-key="${key}" data-default="${def === null ? '' : def}"
                 data-group="${App.esc(f.group || 'sell')}" type="number"
                 value="${value === null ? '' : value}" min="${min === null ? '' : min}"
                 max="${max === null ? '' : max}" step="${f.int ? '1' : 'any'}" style="width:100%;">
          <div class="muted" style="margin-top:4px;font-size:var(--fs-1, 11px);">
            出厂默认：${def === null ? '未下发' : def}
          </div>
        </div>
        <div class="muted" style="flex:2 1 280px;min-width:240px;line-height:1.7;">
          ${App.esc(f.note || '')}
        </div>
      </div>`;
  }

  const TITLES = {
    sell: '卖包参数（只影响新商品 / 手动重算）',
    runtime: '运行时参数（会立即影响已卖出的额度与报价）',
    anchor: '锚模型价格（影响跨模型倍率与报价）',
  };

  function sectionHTML(group, fields, defaults) {
    if (!fields.length) return '';
    const danger = group === 'runtime' || group === 'anchor';
    const title = TITLES[group] || ('其他参数：' + group);
    const heading = `<h3 style="margin:16px 0 8px;font-size:var(--fs-2, 15px);">
      ${App.esc(title)} ${danger ? '<span class="badge err">危险</span>' : ''}</h3>`;
    const warningText = group === 'runtime'
      ? '这两项改了会立刻改变所有存量额度包的消耗速度或用户看到的对比价，不确定就保持默认。'
      : '这些价格会改变跨模型倍率，进而影响存量额度的消耗速度与用户看到的对比价，不确定就保持默认。';
    const warning = danger ? `<p style="margin:0 0 8px;line-height:1.7;color:var(--red-text);">
      ${warningText} 上方「已卖出的额度包不动」只适用于卖包参数。</p>` : '';
    const style = danger
      ? 'margin-top:16px;padding:10px 14px;border-left:3px solid var(--red-text);background:rgba(var(--red-rgb),.06);border-radius:0 8px 8px 0;'
      : '';
    return `<section data-plan-group="${App.esc(group)}" style="${style}">
      ${heading}${warning}${fields.map(f => rowHTML(f, defaults)).join('')}</section>`;
  }

  /** 读取失败也保留第三个标签的内容，不能让整个商品页跟着打不开。 */
  function card(data) {
    const d = data || {};
    const fields = Array.isArray(d.fields) ? d.fields : [];
    if (!fields.length) {
      return `<div class="card span-2" id="plan-params-card"><b>额度包参数</b>
        <p class="muted" style="margin:12px 0 0;">参数读取失败，请刷新。</p></div>`;
    }
    const defaults = d.defaults && typeof d.defaults === 'object' ? d.defaults : {};
    const order = ['sell', 'runtime'];
    fields.forEach(f => {
      const g = f.group || 'sell';
      if (!order.includes(g)) order.push(g);
    });
    const sections = order.map(g =>
      sectionHTML(g, fields.filter(f => (f.group || 'sell') === g), defaults)).join('');
    return `
    <div class="card span-2" id="plan-params-card">
      <b>额度包计算参数</b>
      <p style="margin:8px 0 12px;line-height:1.7;color:var(--amber-text);">
        <b>卖包参数是「同样售价给多少额度」的口径</b>，改错可能直接造成资损或客诉。
        改完先看新建/编辑商品里的售价 ↔ token 换算结果是否正确，再点「按当前参数重算」。
      </p>
      <p class="muted" style="margin:0;line-height:1.7;">${App.esc(d.scope_note || '')}
        <b>其中「已卖出的额度包不动」只适用于卖包参数。</b></p>
      ${sections}
      <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin-top:16px;">
        <button type="button" class="btn primary" id="plan-params-save" disabled>保存参数</button>
        <button type="button" class="btn ghost" id="plan-params-defaults">恢复出厂默认</button>
        <button type="button" class="btn danger" id="plan-recalc">按当前参数重算在售商品</button>
        <span class="muted" id="plan-params-state" role="status">没有未保存的修改</span>
      </div>
    </div>`;
  }

  return { card, num };
})();

window.AdminProductsPlanParamsRender = AdminProductsPlanParamsRender;
