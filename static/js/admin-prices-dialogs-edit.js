/* ============================================================
   管理后台 · 费率规则 — 「改价格」弹窗
   本文件从 admin-prices-dialogs.js 拆出，原文件超 200 行硬上限。
   职责：editPrice 的表单构建 + 提交（改一组金额，整组生效）。
   依赖：admin-prices-render.js（PriceRender）、admin-prices-dialog-util.js
   ============================================================ */
'use strict';

window.PriceDialogEdit = (() => {
  const T = App.esc;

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

  return { editPrice };
})();
