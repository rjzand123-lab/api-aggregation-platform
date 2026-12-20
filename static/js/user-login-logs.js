/* 个人中心 · 登录记录卡片：只展示时间、结果与登录 IP */
'use strict';

const UserLoginLogs = (() => {
  const T = App.esc;
  const REASON = { bad_cred: '用户名或密码错误', locked: '尝试过于频繁被拦截', disabled: '账户已被禁用', db_error: '服务暂时不可用' };

  let page = 1;
  let slot = null;

  // 登录 IP 来自代理/本机时不对用户展示回环地址，避免暴露内部链路
  function isLoopback(ip) {
    return /^127\./.test(ip) || ip === '::1' || ip === '0:0:0:0:0:0:0:1';
  }

  function ipCell(row) {
    const ip = String(row.client_ip || '').trim();
    return '<span class="mono">' + T(ip && !isLoopback(ip) ? ip : '—') + '</span>';
  }

  function rowHtml(row) {
    const ok = row.success === true;
    const badge = ok ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>';
    const reason = ok ? '' : (REASON[row.reason] || row.reason || '登录失败');
    return '<tr>' +
      '<td class="mono">' + T(String(row.created_at || '').slice(0, 19)) + '</td>' +
      '<td>' + badge + (reason ? ' <span class="hint">' + T(reason) + '</span>' : '') + '</td>' +
      '<td>' + ipCell(row) + '</td>' +
      '</tr>';
  }

  function render(d) {
    const list = d.list || [];
    slot.innerHTML =
      '<div class="card" id="login-logs-card">' +
        '<h2>登录记录</h2>' +
        '<p class="hint" style="margin:4px 0 12px;">你的每次登录尝试（含失败）。如果发现不是你本人的登录，请立刻修改密码。</p>' +
        '<div style="overflow-x:auto;"><table>' +
          '<thead><tr><th>时间</th><th>结果</th><th>登录 IP</th></tr></thead>' +
          '<tbody>' + (list.length ? list.map(rowHtml).join('') : '<tr><td colspan="3" class="empty">暂无登录记录</td></tr>') + '</tbody>' +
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
