/* ============================================================
   管理后台 · 模型管理（admin/models.html）— 交互动作层
   职责：状态开关（model_toggle，失败回滚）与编辑弹窗（model_save）
   依赖：common.js（App.esc / App.modal / App.flash）、api.js、admin-common.js
   由 admin-models-20261109-2.js 调用，避免主文件超 200 行
   ============================================================ */
'use strict';

window.ModelsActions = (() => {
  const T = App.esc;

  /**
   * 状态开关：成功后只回调局部更新（不整页刷新），失败把开关拨回原状态
   * @param inp  checkbox 元素（data-tg = 模型名）
   * @param onOk (name, status, message) 成功回调
   */
  async function toggle(inp, onOk) {
    const name = inp.dataset.tg;
    const on = inp.checked;
    inp.disabled = true;
    try {
      const r = await Api.call('/api/admin.php?route=model_toggle', {
        method: 'POST', body: { model_name: name, status: on ? 1 : 0 }, csrf: true,
      });
      const label = inp.closest('.sw').querySelector('.sw-label');
      if (label) label.textContent = on ? '可见' : '隐藏';
      if (onOk) onOk(name, on ? 1 : 0, (r && r.message) || '已更新状态');
    } catch (e) {
      inp.checked = !on; // 回滚 UI（错误提示由 Api.call 统一 flash）
    } finally {
      inp.disabled = false;
    }
  }

  /**
   * 编辑弹窗：upstream_name / tags / sort / status，提交 model_save
   * tags 按逗号分隔字符串提交（后端确认接受字符串，自行 split）
   * @param it 列表项；@param onSaved(message) 保存成功回调
   */
  function edit(it, onSaved) {
    const name = String(it.model_name || '');
    const tags = Array.isArray(it.tags) ? it.tags.join(', ') : (it.tags || '');
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>编辑模型</h3>
        <p class="modal-sub mono">${T(name)}</p>
        <form id="m-edit">
          <label>上游模型名 upstream_name（留空则与模型名一致）</label>
          <input type="text" name="upstream_name" value="${T(it.upstream_name || '')}">
          <label>标签 tags（英文逗号分隔，如 免费,编程）</label>
          <input type="text" name="tags" value="${T(tags)}">
          <label>排序 sort（数值越小越靠前，留空不修改）</label>
          <input type="number" name="sort" step="1">
          <label>状态</label>
          <select name="status">
            <option value="1"${+it.status ? ' selected' : ''}>可见</option>
            <option value="0"${+it.status ? '' : ' selected'}>隐藏</option>
          </select>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`, false);

    document.getElementById('m-edit').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      const body = {
        model_name: name,
        upstream_name: f.upstream_name.value.trim(),
        tags: f.tags.value.trim(),
        status: +f.status.value,
      };
      if (f.sort.value !== '') body.sort = +f.sort.value; // 留空 = 不提交，避免误改排序
      try {
        const r = await Api.call('/api/admin.php?route=model_save', { method: 'POST', body, csrf: true });
        close();
        if (onSaved) onSaved((r && r.message) || '已保存');
      } catch (e) { /* Api 已提示，保留弹窗供修改 */ }
    });
  }

  return { toggle, edit };
})();
