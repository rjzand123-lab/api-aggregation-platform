/* ============================================================
   个人中心 · 请求日志
   ------------------------------------------------------------
   用户自查：我的请求花了多少、有没有失败、上游到底收到了什么。
   会话粘性/密钥绑定出问题时，这是最快的定位手段——不用管理员翻后台。

   数据隔离由后端保证（internal/httpsrv/userlogs.go 按 client_keys.user_id
   过滤），前端只负责展示，不承担任何权限判断。

   列口径（2026-11-28 按需求与管理端对齐）：
     接收时间 / 返回时间 / 客户端（密钥备注名）/ 模型 / 流 / 状态 / 码 /
     耗时 / 输入-输出-缓存 / 错误 / 操作

   · 顶部金额条（余额 / 今日消费 / 累计消费）来自同一个 route=logs 响应
     的 amounts 字段——省掉「去钱包页看一眼再回来」这一步。自用模式下
     后端不给 amounts（null），这里就不渲染金额条。
   · 操作列的「查看请求」走 route=log_payload，后端先校验归属再读盘。
   ============================================================ */
'use strict';

(() => {
  const view = document.getElementById('app-view');
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));

  let page = 1;
  let filter = { key: '', model: '', status: '' };
  let keysCache = [];
  // 金额条只在第一次渲染时插到最前面，翻页/筛选时不重复插入（避免闪烁）
  let amountsHtml = '';

  const fmtMs = n => {
    n = +n || 0;
    if (n <= 0) return '—';
    if (n < 1000) return n + ' ms';
    return (n / 1000).toFixed(2) + ' s';
  };
  const fmtInt = n => (+n || 0).toLocaleString();
  /**
   * 时间格式化。
   *
   * withMs=true 保留毫秒（接收时间用）：排查「是不是排队等上游」时要看
   * 收到请求与上游返回之间差多少毫秒，秒级精度会把 900ms 的排队显示成 0。
   * 数据库里 recv_at 是 datetime(3)，形如 "2026-11-28 17:28:49.356"。
   */
  const fmtTime = (s, withMs) => {
    if (!s) return '—';
    const t = String(s).replace('T', ' ');
    const out = t.slice(0, withMs ? 23 : 19);
    return withMs ? out.replace(/\.000$/, '') : out;
  };

  // ---------------------------------------------------------------- 金额条
  /** 顶部三个数：余额 / 今日消费 / 累计消费（模块缺失或 amounts 为 null 时返回空串） */
  const amountsCard = a => (window.UserLogAmounts ? window.UserLogAmounts.card(a) : '');

  // ---------------------------------------------------------------- 渲染
  const rowHtml = r => {
    // CSS 里成功/失败徽标只有 .badge.ok / .badge.err 两套配色；
    // 旧代码写的是 'bad'，没有对应样式 → 失败徽标是无色灰底，看不出是失败。
    const okCls = r.ok ? 'ok' : 'err';
    const okTxt = r.ok ? '成功' : '失败';
    const tok = fmtInt(r.prompt_tokens) + ' / ' + fmtInt(r.completion_tokens) + ' / ' + fmtInt(r.cached_tokens);
    // 首字（TTFT）挂在耗时列的 title 上：-1 表示非流式/未捕获，不显示假数字
    const ttftNote = +r.ttft_ms >= 0 ? `首字 ${T(fmtMs(r.ttft_ms))}` : '非流式/未捕获首字';
    return `<tr>
      <td class="mono nowrap" title="本站收到请求的时刻（毫秒级）">${T(fmtTime(r.recv_at, true))}</td>
      <td class="mono nowrap" title="写入日志的时刻（含上游响应 + 排队延迟）">${T(fmtTime(r.resp_at))}</td>
      <td>${T(r.key_name || '—')}</td>
      <td class="mono">${T(r.model || '—')}</td>
      <td>${r.stream ? '✓' : '—'}</td>
      <td><span class="badge ${okCls}">${okTxt}</span></td>
      <td class="mono">${T(r.status_code)}</td>
      <td class="mono" title="${T(ttftNote)}">${T(fmtMs(r.response_ms))}</td>
      <td class="mono" title="输入 / 输出 / 命中缓存">${T(tok)}</td>
      <td class="muted" style="max-width:360px;white-space:pre-wrap;word-break:break-word;line-height:1.5;" title="${T(r.error || '')}">${T(r.error || '—')}</td>
      <td>${r.has_payload
        ? '<button class="btn ghost log-view-btn" type="button" data-log-id="' + T(r.id) + '">查看请求</button>'
        : '<span class="muted">—</span>'}</td>
    </tr>`;
  };

  const render = data => {
    const list = data.list || [];
    if (!amountsHtml) amountsHtml = amountsCard(data.amounts);
    const keyOpts = ['<option value="">全部密钥</option>']
      .concat(keysCache.map(k => `<option value="${T(k.id)}"${String(filter.key) === String(k.id) ? ' selected' : ''}>${T(k.name)}</option>`))
      .join('');

    view.innerHTML = amountsHtml + `
      <div class="card">
        <div class="card-head">
          <h2>请求日志</h2>
          <p class="hint" style="margin:4px 0 0;">
            只显示你自己密钥产生的请求。可用于排查「同一对话是否稳定使用同一个源/密钥」。
          </p>
        </div>

        <div style="display:flex;gap:10px;flex-wrap:wrap;align-items:center;margin:14px 0;">
          <select id="f-key">${keyOpts}</select>
          <input id="f-model" type="text" placeholder="按模型筛选，如 deepseek-flash" value="${T(filter.model)}">
          <select id="f-status">
            <option value="">全部状态</option>
            <option value="success"${filter.status === 'success' ? ' selected' : ''}>只看成功</option>
            <option value="error"${filter.status === 'error' ? ' selected' : ''}>只看失败</option>
          </select>
          <button class="btn primary" id="f-go" type="button">查询</button>
          <button class="btn ghost" id="f-reset" type="button">重置</button>
        </div>

        <!-- 横向滚动容器由 table-scroll.js 自动套上（11 列在窄屏会撑破卡片） -->
        <div>
          <table>
            <thead><tr>
              <th>接收时间</th><th>返回时间</th><th>客户端</th><th>模型</th><th>流</th>
              <th>状态</th><th>码</th><th>耗时</th><th>输入 / 输出 / 缓存</th><th>错误</th><th>操作</th>
            </tr></thead>
            <tbody>
              ${list.length ? list.map(rowHtml).join('') : '<tr><td colspan="11" class="empty">暂无记录</td></tr>'}
            </tbody>
          </table>
        </div>

        <div class="pager">
          <button class="btn ghost" id="p-prev" type="button"${data.page <= 1 ? ' disabled' : ''}>上一页</button>
          <span class="hint">第 ${T(data.page)} / ${T(data.pages)} 页 · 共 ${T(data.total)} 条</span>
          <button class="btn ghost" id="p-next" type="button"${data.page >= data.pages ? ' disabled' : ''}>下一页</button>
        </div>
      </div>`;

    bind();
  };

  // ---------------------------------------------------------------- 加载
  const load = async () => {
    const qs = new URLSearchParams({ route: 'logs', page: String(page) });
    if (filter.key) qs.set('key', filter.key);
    if (filter.model) qs.set('model', filter.model);
    if (filter.status) qs.set('status', filter.status);
    view.innerHTML = '<div class="loading">加载中…</div>';
    try {
      const d = await Api.call('/api/user.php?' + qs.toString());
      render(d);
    } catch (e) {
      view.innerHTML = '<p class="empty">' + T(e.message || '加载失败') + '</p>';
    }
  };

  const bind = () => {
    const on = (id, ev, fn) => {
      const el = document.getElementById(id);
      if (el) el.addEventListener(ev, fn);
    };
    on('f-go', 'click', () => {
      filter.key = (document.getElementById('f-key') || {}).value || '';
      filter.model = ((document.getElementById('f-model') || {}).value || '').trim();
      filter.status = (document.getElementById('f-status') || {}).value || '';
      page = 1;
      load();
    });
    on('f-reset', 'click', () => {
      filter = { key: '', model: '', status: '' };
      page = 1;
      load();
    });
    on('p-prev', 'click', () => { if (page > 1) { page--; load(); } });
    on('p-next', 'click', () => { page++; load(); });

    // 「查看请求」：载荷弹窗在 user-logs-payload.js
    view.querySelectorAll('.log-view-btn').forEach(btn => {
      btn.addEventListener('click', () => {
        if (!window.UserLogPayload) {
          App.flash('载荷查看脚本未加载，请强制刷新页面（Ctrl+Shift+R）', true);
          return;
        }
        window.UserLogPayload.open(+btn.dataset.logId, btn);
      });
    });
  };

  // ---------------------------------------------------------------- 启动
  (async () => {
    try {
      const k = await Api.call('/api/user.php?route=keys');
      keysCache = (k && k.keys) || k || [];
      if (!Array.isArray(keysCache)) keysCache = [];
    } catch (e) {
      keysCache = [];
    }
    await load();
  })();
})();
