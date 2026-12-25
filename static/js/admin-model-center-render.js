/* 模型中心 · 列表渲染（筛选栏 / 表格 / 五个区块的行 / 只读快照 / 空行） */
'use strict';

window.ModelCenterRender = (() => {
  const { T, badge, jsonBlock, emptyRow, scopeOpts } = window.ModelCenterUtil;

  const statusBadge = on => (+on ? badge('启用', 'on') : badge('停用', 'off'));
  const orDash = v => (v === null || v === undefined || v === '')
    ? '<span class="muted">—</span>' : T(v);

  function field(label, control, width) {
    return '<div style="min-width:' + (+width || 150) + 'px;"><label>' + T(label)
      + '</label>' + control + '</div>';
  }

  function textInput(id, ph, value, type) {
    return '<input type="' + T(type || 'text') + '" id="' + T(id) + '" value="' + T(value || '')
      + '" placeholder="' + T(ph || '') + '">';
  }

  function filterBar(id, sec, inner) {
    return '<form class="mc-filter" id="' + T(id) + '" data-sec="' + T(sec) + '"'
      + ' style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;margin-bottom:10px;">'
      + inner
      + '<button class="btn" type="submit">筛选</button>'
      + '<button class="btn ghost" type="button" data-reset="' + T(id) + '">重置</button></form>';
  }

  function table(headers, body, cols, emptyText) {
    const head = headers.map(h => '<th>' + T(h) + '</th>').join('');
    return '<table><thead><tr>' + head + '</tr></thead><tbody>'
      + (body || emptyRow(cols, emptyText || '没有记录')) + '</tbody></table>';
  }

  function defsFilter() {
    return filterBar('mc-defs-filter', 'defs',
      field('scope', '<select id="mc-defs-scope">' + scopeOpts('', true) + '</select>', 140)
      + field('模型键', textInput('mc-defs-key', '精确匹配 model_key'), 220));
  }

  function versionsFilter() {
    return filterBar('mc-vers-filter', 'versions',
      field('scope', '<select id="mc-vers-scope">' + scopeOpts('', true) + '</select>', 140)
      + field('模型键', textInput('mc-vers-key', '精确匹配 model_key'), 220));
  }

  function upstreamFilter() {
    return filterBar('mc-up-filter', 'upstream',
      field('供应商 ID', textInput('mc-up-pid', '数字', '', 'number'), 130)
      + field('渠道 ID', textInput('mc-up-cid', '数字', '', 'number'), 130));
  }

  function snapshotFilter() {
    return filterBar('mc-snap-filter', 'snapshots',
      field('渠道 ID', textInput('mc-snap-cid', '数字', '', 'number'), 130)
      + field('上游模型', textInput('mc-snap-model', 'upstream_model'), 200)
      + field('条数', textInput('mc-snap-limit', '默认 100', '100', 'number'), 110));
  }

  function priceFilter() {
    return filterBar('mc-pric-filter', 'prices',
      field('scope', '<select id="mc-pric-scope">' + scopeOpts('', true) + '</select>', 140)
      + field('模型键', textInput('mc-pric-key', '精确匹配 model_key'), 220));
  }

  function defsRow(d) {
    return '<tr><td>' + (+d.id) + '</td>'
      + '<td class="mono">' + T(d.model_key) + '</td>'
      + '<td>' + badge(d.scope || '—', 'mid') + '</td>'
      + '<td>' + jsonBlock(d.capabilities) + '</td>'
      + '<td>' + jsonBlock(d.params) + '</td>'
      + '<td>' + orDash(d.source) + '</td>'
      + '<td><button type="button" class="btn sm ghost" data-edit="' + (+d.id) + '">编辑</button></td></tr>';
  }

  function versionsRow(v) {
    return '<tr><td>' + (+v.id) + '</td>'
      + '<td class="mono">' + T(v.model_key) + '</td>'
      + '<td>' + badge(v.scope || '—', 'mid') + '</td>'
      + '<td>' + T(v.version || '') + '</td>'
      + '<td>' + (+v.status ? badge('当前', 'on') : badge('历史', 'off')) + '</td>'
      + '<td>' + orDash(v.capabilities_def_id) + '</td>'
      + '<td>' + orDash(v.effective_from) + '</td>'
      + '<td>' + orDash(v.effective_to) + '</td>'
      + '<td><button type="button" class="btn sm ghost" data-edit="' + (+v.id) + '">编辑</button></td></tr>';
  }

  function upstreamRow(u) {
    return '<tr><td>' + (+u.id) + '</td>'
      + '<td>' + orDash(u.provider_id) + '</td>'
      + '<td class="mono">' + T(u.upstream_name || '') + '</td>'
      + '<td>' + orDash(u.channel_id) + '</td>'
      + '<td>' + orDash(u.display_name) + '</td>'
      + '<td>' + statusBadge(u.status) + '</td>'
      + '<td><button type="button" class="btn sm ghost" data-edit="' + (+u.id) + '">编辑</button></td></tr>';
  }

  function snapshotRow(s) {
    return '<tr><td>' + (+s.id) + '</td>'
      + '<td>' + orDash(s.provider_id) + '</td>'
      + '<td>' + orDash(s.channel_id) + '</td>'
      + '<td class="mono">' + T(s.upstream_model || '') + '</td>'
      + '<td>' + orDash(s.version) + '</td>'
      + '<td>' + jsonBlock(s.capabilities) + '</td>'
      + '<td class="mono" style="word-break:break-all;">' + T(s.capability_hash || '') + '</td>'
      + '<td>' + orDash(s.captured_from) + '</td>'
      + '<td class="mono">' + T(s.created_at || '') + '</td></tr>';
  }

  function priceRow(p) {
    return '<tr><td>' + (+p.id) + '</td>'
      + '<td class="mono">' + T(p.model_key) + '</td>'
      + '<td>' + badge(p.scope || '—', 'mid') + '</td>'
      + '<td>' + orDash(p.price_rule_id) + '</td>'
      + '<td>' + T(p.version || '') + '</td>'
      + '<td>' + orDash(p.effective_from) + '</td>'
      + '<td>' + orDash(p.effective_to) + '</td>'
      + '<td class="mono">' + T(p.created_at || '') + '</td>'
      + '<td><button type="button" class="btn sm ghost" data-edit="' + (+p.id) + '">编辑</button></td></tr>';
  }

  return {
    defsFilter, versionsFilter, upstreamFilter, snapshotFilter, priceFilter,
    defsRow, versionsRow, upstreamRow, snapshotRow, priceRow, table,
  };
})();
