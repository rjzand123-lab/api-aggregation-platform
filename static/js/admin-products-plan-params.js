/* ============================================================
   「额度包参数」交互与写请求（admin-products-plan-params-actions.js）

   为什么保存只提交脏字段：未改的键不写入，避免覆盖其他管理员刚保存
   的值；为什么恢复默认只回填：给运营反悔机会，但不能绕过保存前确认。
   重算与保存分开：先核对换算器结果，再批量改变在售商品额度。
   ============================================================ */
'use strict';

const AdminProductsPlanParams = (() => {
  const SAVE_URL = '/api/admin?route=plan_params_set';
  const RECALC_URL = '/api/admin?route=plan_recalc';
  const Render = window.AdminProductsPlanParamsRender;
  const num = Render.num;

  function mount(view) {
    if (!view) return;
    const cardEl = view.querySelector('#plan-params-card');
    if (!cardEl) return;
    const saveBtn = cardEl.querySelector('#plan-params-save');
    const defaultsBtn = cardEl.querySelector('#plan-params-defaults');
    const recalcBtn = cardEl.querySelector('#plan-recalc');
    const state = cardEl.querySelector('#plan-params-state');
    if (!saveBtn || !defaultsBtn || !recalcBtn || !state) return;

    const inputs = Array.from(cardEl.querySelectorAll('[data-plan-input]'));
    let busy = false;
    inputs.forEach(input => { input.dataset.saved = input.value; });

    function valueOf(input) {
      const raw = input.value.trim();
      return raw === '' ? null : num(raw);
    }

    function isDirty(input) {
      const v = valueOf(input);
      return v === null || v !== num(input.dataset.saved);
    }

    function sync() {
      let dirty = 0;
      inputs.forEach(input => {
        if (isDirty(input)) dirty++;
        input.disabled = busy;
        const atDefault = input.dataset.default !== '' && valueOf(input) === num(input.dataset.default);
        const row = input.closest('[data-plan-row]');
        const badge = row && row.querySelector('[data-plan-badge]');
        if (badge) {
          badge.textContent = atDefault ? '默认' : '已改';
          badge.className = 'badge ' + (atDefault ? 'on' : 'warn');
        }
      });
      saveBtn.disabled = busy || dirty === 0;
      defaultsBtn.disabled = busy;
      recalcBtn.disabled = busy;
      state.textContent = busy ? '正在请求，请稍候…'
        : (dirty ? `有 ${dirty} 项未保存（保存后才生效）` : '没有未保存的修改');
    }

    function lock(btn, text) {
      busy = true;
      btn.textContent = text;
      sync();
    }

    function unlock() {
      busy = false;
      saveBtn.textContent = '保存参数';
      defaultsBtn.textContent = '恢复出厂默认';
      recalcBtn.textContent = '按当前参数重算在售商品';
      sync();
    }

    function redraw(data) {
      const host = cardEl.parentNode;
      if (!host) return;
      cardEl.outerHTML = Render.card(data);
      mount(host);
    }

    inputs.forEach(input => input.addEventListener('input', sync));

    defaultsBtn.addEventListener('click', () => {
      inputs.forEach(input => {
        if (input.dataset.default !== '') input.value = input.dataset.default;
      });
      sync();
      App.flash('已填回出厂默认值；确认后再点「保存参数」');
    });

    saveBtn.addEventListener('click', async () => {
      const values = Object.create(null);
      let runtimeDirty = false;
      for (const input of inputs) {
        if (!isDirty(input)) continue;
        const row = input.closest('[data-plan-row]');
        const label = row && row.querySelector('label') ? row.querySelector('label').textContent : '该参数';
        const v = valueOf(input);
        if (v === null || !input.checkValidity()) {
          input.focus();
          input.reportValidity();
          App.flash(label + '：请检查数字、允许范围和整数要求', true);
          return;
        }
        values[input.dataset.key] = v;
        // 锚模型价格同样直接改变存量包的消耗倍率，风险与运行时参数同级。
        if (input.dataset.group === 'runtime' || input.dataset.group === 'anchor') runtimeDirty = true;
      }
      if (!Object.keys(values).length) return;
      if (runtimeDirty && !window.confirm('运行时参数或锚模型价格的修改会立即影响已卖出额度的消耗速度，不是只影响新商品。确认保存？')) return;
      lock(saveBtn, '保存中…');
      try {
        const r = await Api.call(SAVE_URL, { method: 'POST', body: { values }, csrf: true }, true);
        redraw(r);
        App.flash('参数已保存');
      } catch (err) {
        unlock();
        AdminCommon.apiErr(err);
      }
    });

    recalcBtn.addEventListener('click', () => {
      if (inputs.some(isDirty)) {
        App.flash('还有未保存的修改；请先保存参数，再按当前已保存值重算', true);
        return;
      }
      App.confirmDialog('将按当前已保存参数重算所有在售额度包商品的额度，此操作不可撤销。'
        + '已卖出的额度包不受影响。确认继续？', doRecalc);
    });

    async function doRecalc() {
      lock(recalcBtn, '重算中…');
      try {
        const r = await Api.call(RECALC_URL, { method: 'POST', csrf: true }, true);
        redraw(r);
        App.flash('已重算 ' + (+r.changed || 0) + ' 个，跳过 ' + (+r.skipped || 0)
          + ' 个（额度已一致）；已卖出的包不受影响');
      } catch (err) {
        unlock();
        AdminCommon.apiErr(err);
      }
    }

    sync();
  }

  return { card: data => Render.card(data), mount };
})();

window.AdminProductsPlanParams = AdminProductsPlanParams;
