/* ============================================================
   管理后台 · 反代渠道（admin/relay.html）- 渲染层
   ① 已配置的反代渠道表（具体源 + 账号 + 启停/编辑/测试/删除）
   ② 协议自检表（实现文件 / 渠道数 / 可达性，可折叠）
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

  function banner(net) {
    net = net || {};
    return '<div class="alert" style="background:rgba(var(--amber-rgb),.08);border-color:rgba(var(--amber-rgb),.35);color:var(--amber);line-height:1.75;">' +
      '<b>⚠ 当前服务器出境限制</b><br>' + T(MATRIX) +
      '<div style="margin-top:6px;opacity:.85;font-size:12px;">境外端点整体：' +
      (net.overseas ? '可达' : '不可达 / 未确认') + '　最近探测：' + T(fmtTs(net.checked_at)) + '</div></div>';
  }

  /** ① 反代渠道单行：账号只显示 relay_account_label 提取的短标签，绝不显示完整凭据 */
  function sourceRow(it) {
    const on = !!it.enabled;
    return '<tr>' +
      '<td><b>' + T(it.name) + '</b><div class="muted">优先级 ' + T(it.priority) + '</div></td>' +
      '<td><span class="badge sm mid">' + T(it.protocol_name) + '</span>' +
      '<div class="muted">' + T(it.protocol) + '</div></td>' +
      '<td class="mono">' + T(it.account || '—') + '</td>' +
      '<td class="cell-fold mono" title="点击展开/收起完整URL">' + T(it.base_url) + '</td>' +
      '<td><span class="badge ' + (it.key_count ? 'on' : 'off') + '">' + T(it.key_count) + ' 个密钥</span></td>' +
      '<td><button type="button" class="btn sm ghost" data-ex="1" title="展开/收起账号与模型明细">' +
      T(it.model_count || 0) + '</button></td>' +
      '<td><span class="badge ' + (on ? 'on' : 'off') + ' relay-status" data-id="' + T(it.id) +
      '" style="cursor:pointer;" title="点击切换启用/停用">' + (on ? '启用' : '停用') + '</span></td>' +
      '<td><div class="row-actions">' +
      '<button type="button" class="btn sm ghost" data-act="edit" data-id="' + T(it.id) + '">编辑</button>' +
      '<button type="button" class="btn sm ghost" data-act="test" data-id="' + T(it.id) + '">测试</button>' +
      '<button type="button" class="btn sm danger" data-act="delete" data-id="' + T(it.id) + '">删除</button>' +
      '</div></td></tr>' + detailRow(it);
  }

  /**
   * ① 展开明细行（默认 display:none，主行「模型数」按钮切换）：
   *   账号块 = keys 全部密钥（备注 + 脱敏账号 + 启用/停用徽章）
   *   模型块 = model_rows（模型名 + ×倍率，null 显示灰「—」，支持图片加 🖼）
   * 后端只下发脱敏 account 标签，不返回 key_value，本页永不渲染完整凭据。
   */
  function detailRow(it) {
    const keys = Array.isArray(it.keys) ? it.keys : [];
    const mrows = Array.isArray(it.model_rows) ? it.model_rows : [];
    const accs = keys.length ? keys.map(k => {
      // enabled 兼容 1/0 与 true/false 两种后端形态
      const on = !(k.enabled === false || k.enabled === 0 || k.enabled === '0');
      return '<div class="muted" style="line-height:1.9;">' +
        '<span class="badge ' + (on ? 'on' : 'off') + ' sm">' + (on ? '启用' : '停用') + '</span> ' +
        T(k.note || '（无备注）') + ' · <span class="mono">' + T(k.account || '—') + '</span></div>';
    }).join('') : '<div class="muted">该渠道没有密钥</div>';
    const mdl = mrows.length ? mrows.map(m => {
      const has = !(m.multiplier === null || m.multiplier === undefined || m.multiplier === '');
      return '<div class="muted" style="line-height:1.9;">' +
        '<span class="badge off sm">' + T(m.id) + '</span> ' +
        (has ? '<span class="badge mid sm">×' + T(+m.multiplier) + '</span>'
          : '<span class="muted" title="该渠道未提供倍率">—</span>') +
        (m.vision ? ' <span title="支持图片输入">🖼</span>' : '') + '</div>';
    }).join('') : '<div class="muted">该渠道暂无模型</div>';
    return '<tr data-detail="1" style="display:none;"><td colspan="8" style="padding:8px 14px;">' +
      '<div class="hint" style="display:inline;">账号 ' + T(keys.length) + '：</div>' +
      '<div style="margin:6px 0 12px;">' + accs + '</div>' +
      '<div class="hint" style="display:inline;">模型 ' + T(mrows.length) + '：</div>' +
      '<div style="margin-top:6px;">' + mdl + '</div></td></tr>';
  }

  function sourcesCard(items) {
    items = items || [];
    const body = items.length ? items.map(sourceRow).join('')
      : '<tr><td colspan="8" class="empty">还没有反代渠道，点右上角「＋ 新增反代渠道」添加</td></tr>';
    return '<div class="card">' +
      '<h3 style="margin:0 0 10px;font-size:14.5px;">已配置的反代渠道 ' + T(items.length) + '</h3>' +
      '<table><tr><th>名称</th><th>协议</th><th>账号</th><th>上游URL</th><th>密钥数</th>' +
      '<th>模型数</th><th>状态</th><th>操作</th></tr><tbody>' + body + '</tbody></table></div>';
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
      '<summary style="cursor:pointer;font-size:14.5px;font-weight:600;">② 协议自检（实现文件 / 可达性）</summary>' +
      '<div style="display:flex;justify-content:space-between;align-items:center;margin:12px 0;gap:12px;">' +
      '<span class="muted">' + T(progress || '探测结果缓存 5 分钟；单次只探一个渠道，避免后台卡顿。') + '</span>' +
      '<button type="button" class="btn ghost" id="probe-all"' + (busy ? ' disabled' : '') + '>' +
      (busy ? '探测中…' : '探测全部') + '</button></div>' +
      '<table><tr><th>渠道</th><th>认证方式</th><th>实现文件</th><th>渠道数 (启用/总)</th>' +
      '<th>模型数</th><th>可达性</th><th>操作</th></tr><tbody>' + body + '</tbody></table>' +
      (items.length ? '' : '<p class="empty">暂无已登记的反代协议</p>') + '</details></div>';
  }

  return { banner, sourcesCard, probeCard };
})();
