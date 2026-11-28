/* ============================================================
   个人中心 · 请求日志
   ------------------------------------------------------------
   用户自查：我的请求落在哪个源、哪把密钥、花了多少、有没有失败。
   会话粘性/密钥绑定出问题时，这是最快的定位手段——不用管理员翻后台。

   数据隔离由后端保证（internal/httpsrv/userlogs.go 按 client_keys.user_id
   过滤），前端只负责展示，不承担任何权限判断。
   ============================================================ */
'use strict';

(() => {
  const view = document.getElementById('app-view');
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));

  let page = 1;
  let filter = { key: '', model: '', status: '' };
  let keysCache = [];

  const fmtMs = n => {
    n = +n || 0;
    if (n <= 0) return '—';
    if (n < 1000) return n + ' ms';
    return (n / 1000).toFixed(2) + ' s';
  };
  const fmtCost = v => {
    const n = +v || 0;
    if (n === 0) return '—';
    return '¥' + n.toFixed(6).replace(/0+$/, '').replace(/\.$/, '');
  };
  const fmtTime = s => {
    if (!s) return '—';
    return String(s).replace('T', ' ').slice(0, 19);
  };

  // ---------------------------------------------------------------- 渲染
  const rowHtml = r => {
    const okCls = r.ok ? 'ok' : 'bad';
    const okTxt = r.ok ? '成功' : '失败';
    return `<tr>
      <td class="nowrap">${T(fmtTime(r.created_at))}</td>
      <td>${T(r.model || '—')}</td>
      <td>${T(r.key_name || '—')}</td>
      <td>${T(r.source_name || '—')}<span class="hint">${r.source_protocol ? ' · ' + T(r.source_protocol) : ''}</span></td>
      <td><span class="badge ${okCls}">${okTxt}</span></td>
      <td class="num">${fmtMs(r.ttft_ms)}</td>
      <td class="num">${fmtMs(r.response_ms)}</td>
      <td class="num">${T(r.prompt_tokens)} / ${T(r.completion_tokens)}</td>
      <td class="num">${T(fmtCost(r.cost))}</td>
      <td>${r.error ? T(r.error) : '—'}</td>
    </tr>`;
  };

  const render = data => {
    const list = data.list || [];
    const keyOpts = ['<option value="">全部密钥</option>']
      .concat(keysCache.map(k => `<option value="${k.id}"${String(filter.key) === String(k.id) ? ' selected' : ''}>${T(k.name)}</option>`))
      .join('');

    view.innerHTML = `
      <div class="card">
        <div class="card-head">
          <h2>请求日志</h2>
          <p class="hint" style="margin:4px 0 0;">
            只显示你自己密钥产生的请求。可用于排查「同一对话是否稳定使用同一个源/密钥」。
          </p>
        </div>

        <div class="filters">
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

        <div class="table-wrap">
          <table class="table">
            <thead><tr>
              <th>时间</th><th>模型</th><th>我的密钥</th><th>实际走的源</th>
              <th>结果</th><th>首字</th><th>耗时</th><th>输入/输出 token</th><th>花费</th><th>错误</th>
            </tr></thead>
            <tbody>
              ${list.length ? list.map(rowHtml).join('') : '<tr><td colspan="10" class="empty">暂无记录</td></tr>'}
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
