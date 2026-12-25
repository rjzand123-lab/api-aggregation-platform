/* 模型中心 · 共用工具（下拉选项 / JSON 展示 / 统一表单弹窗 / 字段读取） */
'use strict';

window.ModelCenterUtil = (() => {
  const T = App.esc;
  const SCOPE = [['public', '公共（public）'], ['upstream', '上游（upstream）']];
  const SCOPE_TEXT = { public: '公共（public）', upstream: '上游（upstream）' };

  function opts(list, cur) {
    return list.map(([v, label]) => '<option value="' + T(v) + '"'
      + (String(cur) === String(v) ? ' selected' : '') + '>' + T(label) + '</option>').join('');
  }

  function scopeOpts(cur, allowAll) {
    const list = allowAll ? [['', '全部']].concat(SCOPE) : SCOPE;
    return opts(list, cur);
  }

  function scopeLabel(v) {
    return SCOPE_TEXT[v] || v || '—';
  }

  function jsonBlock(raw) {
    let txt = String(raw || '');
    try { txt = JSON.stringify(JSON.parse(txt || '{}'), null, 2); } catch (e) { /* 非法 JSON 原样展示 */ }
    return '<pre class="mono" style="max-height:160px;overflow:auto;margin:0;font-size:var(--fs-1,11px);">'
      + T(txt) + '</pre>';
  }

  /** 表格内 JSON 单元格：单行截断，完整内容放 title，避免撑破表格 */
  function jsonCell(raw) {
    const s = String(raw || '').trim() || '{}';
    const one = s.replace(/\s+/g, ' ');
    const shown = one.length > 40 ? one.slice(0, 40) + '…' : one;
    return '<span class="mo-json" title="' + T(one.slice(0, 500)) + '">' + T(shown) + '</span>';
  }

  function badge(text, cls) {
    return '<span class="badge ' + (cls || 'off') + ' sm">' + T(text) + '</span>';
  }

  function emptyRow(cols, text) {
    return '<tr><td colspan="' + (+cols) + '" class="empty">' + T(text) + '</td></tr>';
  }

  function val(id) {
    const el = document.getElementById(id);
    return el ? String(el.value || '').trim() : '';
  }

  function num(id) {
    const n = parseInt(val(id), 10);
    return isNaN(n) ? 0 : n;
  }

  /** 校验 JSON 文本域：空串放行；否则必须解析为普通对象 */
  function parseJsonField(raw, label) {
    const s = String(raw || '').trim();
    if (!s) return { ok: true, val: '', msg: '' };
    let v;
    try { v = JSON.parse(s); } catch (e) {
      return { ok: false, val: '', msg: label + ' 不是合法的 JSON：' + e.message };
    }
    if (!v || typeof v !== 'object' || Array.isArray(v)) {
      return { ok: false, val: '', msg: label + ' 必须是 JSON 对象（形如 {"key":true}）' };
    }
    return { ok: true, val: JSON.stringify(v), msg: '' };
  }

  /** 统一新增/编辑弹窗：submit 返回空串=成功，返回文案=校验失败 */
  function openForm(title, bodyHTML, submit, okMsg) {
    const close = App.modal(
      '<div class="modal" style="max-width:640px;">'
      + '<button class="modal-close" data-close>×</button>'
      + '<h3>' + T(title) + '</h3>'
      + '<form id="mc-form">' + bodyHTML + '</form>'
      + '<div class="modal-actions">'
      + '<button type="button" class="btn ghost" data-close>取消</button>'
      + '<button type="button" class="btn primary" id="mc-save">保存</button>'
      + '</div></div>');
    const form = document.getElementById('mc-form');
    if (form) form.addEventListener('submit', ev => { ev.preventDefault(); document.getElementById('mc-save').click(); });
    document.getElementById('mc-save').addEventListener('click', async () => {
      const btn = document.getElementById('mc-save');
      if (!btn || btn.disabled) return;
      btn.disabled = true;
      let err = '';
      try { err = await submit(); }
      catch (e) { AdminCommon.apiErr(e); btn.disabled = false; return; }
      btn.disabled = false;
      if (err) { App.flash(err, true); return; }
      close();
      App.flash(okMsg || '已保存');
    });
  }

  return {
    T, SCOPE, opts, scopeOpts, scopeLabel, jsonBlock, jsonCell, badge, emptyRow,
    val, num, parseJsonField, openForm,
  };
})();
