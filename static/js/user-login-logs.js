/* 个人中心 · 登录记录卡片：展示自己的登录成功/失败，含 IP 与还原线索 */
'use strict';

const UserLoginLogs = (() => {
  const T = App.esc;
  const REASON = { bad_cred: '用户名或密码错误', locked: '尝试过于频繁被拦截', db_error: '服务暂时不可用' };
  const VIA = { direct: '直连', 'x-real-ip': '同机反代', 'frp-xff': '穿透链路', cloudflare: 'Cloudflare', 'cdn-header': 'CDN 透传' };

  let page = 1;
  let slot = null;

  function ipCell(row) {
    const main = T(row.client_ip || '—');
    const extra = [];
    if (row.client_ip_direct && row.client_ip_direct !== row.client_ip) {
      extra.push('直连 ' + T(row.client_ip_direct));
    }
    if (row.ip_forwarded) {
      extra.push('原始转发 ' + T(row.ip_forwarded));
    }
    if (!extra.length) { return '<span class="mono">' + main + '</span>'; }
    return '<span class="mono">' + main + '</span><div class="hint" style="margin-top:4px;word-break:break-all;">' + extra.join(' · ') + '</div>';
  }

  function rowHtml(row) {
    const ok = row.success === true;
    const badge = ok ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>';
    const reason = ok ? '' : (REASON[row.reason] || row.reason || '登录失败');
    return '<tr>' +
      '<td class="mono">' + T(String(row.created_at || '').slice(0, 19)) + '</td>' +
      '<td>' + badge + (reason ? ' <span class="hint">' + T(reason) + '</span>' : '') + '</td>' +
      '<td>' + ipCell(row) + '</td>' +
      '<td>' + T(VIA[row.ip_via] || row.ip_via || '—') + '</td>' +
      '</tr>';
  }

  function render(d) {
    const list = d.list || [];
    slot.innerHTML =
      '<div class="card" id="login-logs-card">' +
        '<h2>登录记录</h2>' +
        '<p class="hint" style="margin:4px 0 12px;">你的每次登录尝试（含失败）。如果发现不是你本人的登录，请立刻修改密码。</p>' +
        '<div style="overflow-x:auto;"><table>' +
          '<thead><tr><th>时间</th><th>结果</th><th>IP</th><th>来源方式</th></tr></thead>' +
          '<tbody>' + (list.length ? list.map(rowHtml).join('') : '<tr><td colspan="4" class="empty">暂无登录记录</td></tr>') + '</tbody>' +
        '</table></div>' +
        '<div class="pager">' +
          '<button class="btn ghost" id="ll-prev" type="button"' + (d.page <= 1 ? ' disabled' : '') + '>上一页</button>' +
          '<span class="hint">第 ' + T(d.page) + ' / ' + T(d.pages) + ' 页 · 共 ' + T(d.total) + ' 条</span>' +
          '<button class="btn ghost" id="ll-next" type="button"' + (d.page >= d.pages ? ' disabled' : '') + '>下一页</button>' +
        '</div>' +
      '</div>';
    const prev = document.getElementById('ll-prev');
    const next = document.getElementById('ll-next');
    if (prev) prev.addEventListener('click', () => { if (page > 1) { page--; load(); } });
    if (next) next.addEventListener('click', () => { if (page < (d.pages || 1)) { page++; load(); } });
  }

  async function load() {
    if (!slot) return;
    slot.innerHTML = '<div class="loading">加载中…</div>';
    try {
      const d = await Api.call('/api/user?route=login_logs&page=' + page, {}, true);
      render(d);
    } catch (e) {
      slot.innerHTML = '<p class="empty">' + T(e.message || '加载失败') + '</p>';
    }
  }

  function mount(el) {
    slot = el;
    if (slot) load();
  }

  return { mount };
})();