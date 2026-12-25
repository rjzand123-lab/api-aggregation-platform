/* 管理端·调度与会话：通用渲染辅助（表格/键值/表单字段/URL 拼装）。 */
'use strict';

window.DispatchRender = (() => {
  const T = App.esc;

  function fmt(v) {
    if (v === null || v === undefined) return '';
    if (typeof v === 'object') {
      try { return JSON.stringify(v); } catch (e) { return String(v); }
    }
    return String(v);
  }

  function columns(items) {
    const cols = [];
    (items || []).forEach(it => {
      Object.keys(it || {}).forEach(k => { if (cols.indexOf(k) === -1) cols.push(k); });
    });
    return cols;
  }

  function table(items, emptyText, extraHead, extraCell) {
    const list = items || [];
    if (!list.length) {
      return '<table><tbody><tr><td class="empty">' + T(emptyText || '没有记录') + '</td></tr></tbody></table>';
    }
    const cols = columns(list);
    const head = cols.map(k => '<th>' + T(k) + '</th>').join('') + (extraHead || '');
    const body = list.map(it => '<tr>'
      + cols.map(k => '<td>' + T(fmt(it[k])) + '</td>').join('')
      + (extraCell ? extraCell(it) : '') + '</tr>').join('');
    return '<table><thead><tr>' + head + '</tr></thead><tbody>' + body + '</tbody></table>';
  }

  function kv(map) {
    const obj = map || {};
    const keys = Object.keys(obj);
    if (!keys.length) return '<div class="empty">没有数据</div>';
    const rows = keys.map(k => '<tr><td class="mono">' + T(k) + '</td><td>' + T(fmt(obj[k])) + '</td></tr>').join('');
    return '<table><tbody>' + rows + '</tbody></table>';
  }

  function idOf(it, keys) {
    for (const k of keys) {
      const n = +(it && it[k]);
      if (n > 0) return n;
    }
    return 0;
  }

  function url(route, params) {
    const q = new URLSearchParams({ route: route });
    const src = params || {};
    Object.keys(src).forEach(k => {
      const v = src[k];
      if (v !== '' && v !== null && v !== undefined) q.set(k, v);
    });
    return '/api/admin?' + q.toString();
  }

  function val(id) {
    const el = document.getElementById(id);
    return el ? String(el.value).trim() : '';
  }

  function field(prefix, name, label, type, opts) {
    const id = prefix + name;
    let ctl;
    if (type === 'select') {
      ctl = '<select id="' + id + '">' + (opts || []).map(o => {
        const v = Array.isArray(o) ? o[0] : o;
        const t = Array.isArray(o) ? o[1] : o;
        return '<option value="' + T(v) + '">' + T(t) + '</option>';
      }).join('') + '</select>';
    } else if (type === 'number') {
      ctl = '<input type="number" min="1" id="' + id + '" placeholder="' + T(label) + '">';
    } else if (type === 'datetime-local') {
      ctl = '<input type="datetime-local" id="' + id + '">';
    } else {
      ctl = '<input type="text" id="' + id + '" placeholder="' + T(label) + '">';
    }
    return '<div style="min-width:150px;"><label for="' + id + '">' + T(label) + '</label>' + ctl + '</div>';
  }

  function collect(prefix, names) {
    const out = {};
    (names || []).forEach(n => {
      const v = val(prefix + n);
      if (v !== '') out[n] = v;
    });
    return out;
  }

  return { T, fmt, table, kv, idOf, url, val, field, collect };
})();
