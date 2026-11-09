/* ============================================================
   管理后台 · 反代渠道自检（admin/relay.html）- 渲染层
   只负责 HTML 片段；数据与交互见 admin-relay.js
   ============================================================ */
'use strict';

const RelayRender = (() => {
  const T = App.esc;
  const AUTH = {
    qr: '扫码登录',
    pat: 'PAT 登录',
    device_code: '设备码',
    api_key: 'API Key',
    creds_json: '凭据 JSON'
  };
  // 2026-11-09 本服务器实测矩阵：原样展示，避免管理员误判「代码没写」为「渠道能用」
  const MATRIX = 'oauth2.googleapis.com、cloudcode-pa.googleapis.com、api.openai.com 从本服务器直连超时；' +
    'api.anthropic.com 返回 403（可达）；国内域名可达；AWS OIDC 可达；chat.qwen.ai 被 WAF 拦（405）。' +
    '所以境外渠道（gemini-cli，以及未来 codex / grok）在这台机器上不可用。';

  const fmtTs = ts => ts ? new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false }) : '尚未探测';

  function probeBadge(p) {
    p = p || { state: 'unknown' };
    if (p.state === 'ok') {
      return '<span class="badge ok">可达 (HTTP ' + T(p.http) + ')</span>' +
        '<div class="muted">' + T(p.ms) + 'ms · ' + T(fmtTs(p.checked_at)) + '</div>';
    }
    if (p.state === 'fail') {
      return '<span class="badge err">不通</span>' +
        '<div class="muted">' + (p.ms ? T(p.ms) + 'ms · ' : '') + T(fmtTs(p.checked_at)) + '</div>';
    }
    return '<span class="badge off">未探测</span>';
  }

  function banner(net) {
    net = net || {};
    return '<div class="alert" style="background:rgba(var(--amber-rgb),.08);border-color:rgba(var(--amber-rgb),.35);color:var(--amber);line-height:1.75;">' +
      '<b>⚠ 当前服务器出境限制</b><br>' + T(MATRIX) +
      '<div style="margin-top:6px;opacity:.85;font-size:12px;">境外端点整体：' +
      (net.overseas ? '可达' : '不可达 / 未确认') + '　最近探测：' + T(fmtTs(net.checked_at)) + '</div></div>';
  }

  function row(it, probing, busy) {
    const f = it.impl_files || { present: 0, total: 0, missing: [] };
    const s = it.sources || { enabled: 0, total: 0 };
    const full = f.present >= f.total && f.total > 0;
    const missing = (f.missing || []).length
      ? '<div class="muted" title="' + T((f.missing || []).join('、')) + '">缺失 ' + f.missing.length + ' 个</div>'
      : '';
    const disabled = probing || busy ? ' disabled' : '';
    return '<tr>' +
      '<td><b>' + T(it.name) + '</b><div class="muted">' + T(it.id) + '</div>' +
      '<div class="muted" style="line-height:1.5;">' + T(it.note) + '</div></td>' +
      '<td><span class="badge mid">' + T(AUTH[it.auth_kind] || it.auth_kind || '未知') + '</span>' +
      '<div class="muted" style="line-height:1.5;">' + T(it.credential) + '</div></td>' +
      '<td><b>' + T(f.present) + ' / ' + T(f.total) + '</b> ' +
      '<span class="badge ' + (full ? 'ok' : 'err') + '">' + (full ? '完整' : '缺失') + '</span>' + missing + '</td>' +
      '<td><b>' + T(s.enabled) + '</b> / ' + T(s.total) + '</td>' +
      '<td>' + T(it.models || 0) + '</td>' +
      '<td>' + probeBadge(it.probe) + '</td>' +
      '<td><button type="button" class="btn sm ghost" data-probe="' + T(it.id) + '"' + disabled + '>' +
      (probing ? '探测中…' : '探测') + '</button></td></tr>';
  }

  function table(items, probing, progress, busy) {
    items = items || [];
    const body = items.map(it => row(it, !!probing[it.id], busy)).join('');
    return '<div class="card">' +
      '<div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:12px;gap:12px;">' +
      '<span class="muted" id="probe-progress">' + T(progress || '探测结果缓存 5 分钟；单次只探一个渠道，避免后台卡顿。') + '</span>' +
      '</div>' +
      '<table><tr><th>渠道</th><th>认证方式</th><th>实现文件</th><th>渠道数 (启用/总)</th>' +
      '<th>模型数</th><th>可达性</th><th>操作</th></tr><tbody>' + body + '</tbody></table>' +
      (items.length ? '' : '<p class="empty">暂无已登记的反代协议</p>') + '</div>';
  }

  return { banner, table };
})();
