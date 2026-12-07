/* ============================================================
   管理后台 · 协议自检渲染（admin/sources.html 底部折叠面板）
   （2026-12-07 渠道合并：反代渠道页并入 API源 页，本模块随迁）
   ② 协议自检表（实现文件 / 渠道数 / 可达性，可折叠）+ 顶部出境限制横幅
   从 admin-relay-render*.js 拆出（原文件超过 200 行硬上限）。
   依赖：App.esc；数据与交互见 admin-relay.js。
   ============================================================ */
'use strict';

const RelayProbeRender = (() => {
  const T = App.esc;
  const AUTH = {
    qr: '扫码登录',
    pat: 'PAT 登录',
    device_code: '设备码',
    api_key: 'API Key',
    creds_json: '凭据 JSON',
    upload_file: '上传文件解析'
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

  /** 出境限制提示：默认折叠成一行状态，不抢页面主视觉（需要时点开看矩阵） */
  function banner(net) {
    net = net || {};
    return '<details class="alert" style="background:rgba(var(--amber-rgb),.08);border-color:rgba(var(--amber-rgb),.35);color:var(--amber);line-height:1.7;padding:10px 14px;">' +
      '<summary style="cursor:pointer;font-weight:600;">⚠ 当前服务器出境限制 · 境外端点整体：' +
      (net.overseas ? '可达' : '不可达 / 未确认') + '（最近探测 ' + T(fmtTs(net.checked_at)) + '）</summary>' +
      '<div style="margin-top:8px;font-size:var(--fs-1, 11px);opacity:.9;">' + T(MATRIX) + '</div></details>';
  }

  function probeRow(it, probing, busy) {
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

  /** ② 协议自检：默认折叠，保留原有实现文件/渠道数/可达性内容 */
  function probeCard(items, probing, progress, busy) {
    items = items || [];
    const body = items.map(it => probeRow(it, !!probing[it.id], busy)).join('');
    return '<div class="card"><details>' +
      '<summary style="cursor:pointer;font-size:var(--fs-1, 11px);font-weight:600;">② 协议自检（实现文件 / 可达性）</summary>' +
      '<div style="display:flex;justify-content:space-between;align-items:center;margin:12px 0;gap:12px;">' +
      '<span class="muted">' + T(progress || '探测结果缓存 5 分钟；单次只探一个渠道，避免后台卡顿。') + '</span>' +
      '<button type="button" class="btn ghost" id="probe-all"' + (busy ? ' disabled' : '') + '>' +
      (busy ? '探测中…' : '探测全部') + '</button></div>' +
      '<table><tr><th>渠道</th><th>认证方式</th><th>实现文件</th><th>渠道数 (启用/总)</th>' +
      '<th>模型数</th><th>可达性</th><th>操作</th></tr><tbody>' + body + '</tbody></table>' +
      (items.length ? '' : '<p class="empty">暂无已登记的反代协议</p>') + '</details></div>';
  }

  return { banner, probeCard };
})();
