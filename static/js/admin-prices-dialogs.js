/* ============================================================
   管理后台 · 费率规则 — 弹窗总入口
   本文件从 admin-prices-dialogs.js 拆出，原文件超 200 行硬上限。
   三个弹窗现已按职责分片，本文件只做：
     1. 保留对外接口 window.PriceDialog = {manageModels, editPrice, rename}
        （调用方 admin-prices.js 的调用点不受影响）
     2. 自带 rename 弹窗（改名，体量小，不单独分片）
   分片位置：
     · admin-prices-dialog-util.js     共享工具（flattenSources / groupBody）
     · admin-prices-dialogs-models.js  管理模型弹窗的候选列表
     · admin-prices-dialogs-manage.js  管理模型弹窗本体
     · admin-prices-dialogs-edit.js    改价格弹窗
   依赖：App.modal / App.esc / App.flash、api.js、admin-prices-render.js
   ============================================================ */
'use strict';

window.PriceDialog = (() => {
  const T = App.esc;
  const P = () => window.PriceRender;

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

  // 两个大弹窗的实现已拆到独立分片，这里透传以保持原调用点不变
  return {
    manageModels: (g, opts) => PriceDialogManage.manageModels(g, opts),
    editPrice: (g, opts) => PriceDialogEdit.editPrice(g, opts),
    rename,
  };
})();
