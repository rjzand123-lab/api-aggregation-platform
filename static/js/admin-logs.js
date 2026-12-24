/* ============================================================
   管理后台 · 请求日志（admin/logs.html）— 主文件
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  const fmt = n => (n || 0).toLocaleString();
  const tokCell = i => fmt(+i.prompt_tokens || 0) + ' / ' + fmt(+i.completion_tokens || 0) + ' / ' + fmt(+i.cached_tokens || 0);
  let logFilter = {};
  // 默认按会话（会话 ID）折叠：多会话并发时先看「哪些对话在跑」，
  // 需要逐条时再切「逐条展开」。
  let logGroup = 'session';

  /** 日志列表容器（页内标签的「日志列表」面板）；只重绘列表块，避免重建标签栏。 */
  const logHost = () => document.getElementById('log-host') || view;

  const LOG_COLS = {
    none: '<tr><th class="col-time">接收时间</th><th class="col-back">返回时间</th><th class="col-client">客户端</th><th class="col-source">源</th><th class="col-keynote">密钥备注</th><th class="col-ip" title="最终认定的客户端 IP；下方小字是直连来源，出现「可疑」表示客户端自己带了转发头">请求 IP</th><th class="col-sess">会话 ID</th><th class="col-model">模型</th><th class="col-params" title="本次请求实际发往上游的参数摘要（思考 / 最大输出 / 工具等），无需开启请求落盘">参数</th><th class="col-stream">流</th><th class="col-status">状态</th><th class="col-code">码</th><th class="col-ms">耗时</th><th class="col-tokens" title="输入(未命中) / 输出 / 缓存命中">输入 / 输出 / 缓存</th><th class="col-diag" title="质量诊断：上游真实模型、是否裁剪、尝试次数、结束原因、响应状态、协议校验">诊断</th><th class="col-err">错误</th><th class="col-ops">操作</th></tr>',
    session: '<tr><th class="col-sess">会话（会话 ID）</th><th class="col-code">请求数</th><th class="col-ms">时间范围</th><th class="col-model">模型 / 源</th><th class="col-status">结果</th><th class="col-ops">操作</th></tr>',
    merged: '<tr><th class="col-ms">时间段</th><th class="col-code">耗时</th><th class="col-tokens">Token</th></tr>',
  };

  /** 各分组方式的说明文案 */
  const GROUP_HINT = {
    none: '逐条展示每次调用记录。可点上方的「按会话折叠」把同一段对话的请求合成一行。',
    session: '按会话（会话 ID）折叠：同一段对话的所有请求自动归为一行，跨小时也不会被切断——多会话并发时靠它分辨哪条请求属于哪段对话、走了哪个上游源。',
    merged: '按固定窗口合并：同客户端、同模型、同一窗口内的记录自动归为一行（点击可查看每次调用的密钥/状态等明细），避免重试/切换日志堆积。',
  };

  /** URL 上的会话锁定值（空=未锁定） */
  const sessFilterOn = () => new URLSearchParams(location.search).get('session') || '';

  /** 按需加载某段会话的明细（列表接口只给摘要，展开时再取） */
  async function loadSessionDetail(fp) {
    const qs = ['route=logs_session', 'session=' + encodeURIComponent(fp)];
    const parts = LogsFilterForm.queryParts(logFilter);
    if (parts.length) qs.push(...parts);
    const d = await Api.call('/api/admin?' + qs.join('&'));
    return Array.isArray(d.items) ? d.items : [];
  }

  async function loadLogs(page = 1) {
    const host = logHost();
    host.innerHTML = '<div class="loading">加载中…</div>';
    // 筛选条件统一由 LogsFilterForm 序列化（新增维度只需改那一个文件）
    const qs = ['group=' + logGroup].concat(LogsFilterForm.queryParts(logFilter));
    // 会话筛选走 URL 参数：会话行上的「只看」链接直接带 ?session=，刷新后仍生效。
    // 它不进表单，所以不占筛选表单的位置，只作为一次性的「锁定到这段对话」。
    const sessQ = new URLSearchParams(location.search).get('session');
    if (sessQ) qs.push('session=' + encodeURIComponent(sessQ));
    let d;
    try { d = await Api.call('/api/admin?route=logs&page=' + page + (qs.length ? '&' + qs.join('&') : '')); } catch (e) { return apiErr(e); }
    // 载荷落盘降级横幅（payload_alert=null 表示正常，不渲染）
    const payloadAlert = d.payload_alert
      ? `<div class="alert err" style="margin-bottom:16px;"><b>⚠️ 载荷落盘降级中</b>：请求体/上游响应体写文件失败，正文已回落数据库（超 2MB 自动分段存储，<b>不截断</b>）。<br>原因：${T(d.payload_alert.reason)} · 自 ${T(d.payload_alert.since)} · 已失败 ${+d.payload_alert.count} 次。文件恢复可写后会自动重新落盘并清除本提示。</div>`
      : '';
    // 载荷记录开关关闭：新记录不存请求体，列表里没有「查看请求」按钮，这里说明原因与开启位置
    const payloadOff = +d.payload_log === 1 ? ''
      : `<div class="notice info" style="margin-bottom:16px;">当前<b>请求载荷记录</b>处于关闭状态（系统设置 → 请求载荷记录）：
          新记录的请求体不会被保存，所以列表里没有「查看请求」按钮。需要回看某次对话上游实际收到的参数时，
          先在系统设置打开该开关，<b>之后的新请求</b>才会有载荷（历史记录无法补录）。</div>`;
    host.innerHTML = payloadOff + payloadAlert + `
      <div class="view-head"><h2>请求日志（${d.total} ${d.group === 'none' ? '条' : '组'}）</h2></div>
      <div class="card">
        ${LogsFilterForm.html(d, logFilter)}
        <div class="log-grpbar">
          <span class="hint">分组方式：</span>
          ${[['session', '按会话折叠'], ['none', '逐条展开'], ['10m', '每10分钟'], ['1h', '每1小时'], ['1d', '每天']].map(([v, t]) =>
            '<button type="button" class="btn ghost grp-btn' + (logGroup === v ? ' active' : '') + '" data-grp="' + v + '">' + t + '</button>').join('')}
          ${d.group === 'session' ? '<button type="button" class="btn ghost" id="log-expand-all" style="margin-left:auto;">查看全部会话明细</button>' : ''}
        </div>
        ${sessFilterOn() ? '<div class="notice info" style="margin-top:10px;display:flex;gap:8px;align-items:center;flex-wrap:wrap;">'
          + '<span>已锁定到会话 <b>' + T(sessFilterOn().slice(0, 8)) + '</b>，只显示这段对话的请求。</span>'
          + '<button class="btn sm ghost" type="button" id="sess-clear">取消锁定</button></div>' : ''}
        <p class="hint" style="margin-top:10px;">${GROUP_HINT[d.group] || GROUP_HINT.none}</p>
        <div class="log-table-wrap">
          <table class="log-table" style="margin-top:10px;">
            ${LOG_COLS[d.group] || LOG_COLS.none}
            <tbody id="log-rows"></tbody>
          </table>
        </div>
        <div class="pager" id="log-pager"></div>
      </div>`;
    const tbody = document.getElementById('log-rows');
    const groups = d.groups || [];
    const cols = d.group === 'none' ? 17 : d.group === 'session' ? 6 : 3;
    if (!groups.length) {
      tbody.innerHTML = '<tr><td colspan="' + cols + '" class="empty">没有符合条件的记录</td></tr>';
    } else if (!window.LogsRender) {
      // 旧缓存页面：admin-logs-render-20261110.js / admin-logs-group.js 未被加载，自动刷新一次拉取新页面
      if (!sessionStorage.getItem('logs-stale-retry')) {
        sessionStorage.setItem('logs-stale-retry', '1');
        location.reload();
        return;
      }
      sessionStorage.removeItem('logs-stale-retry');
      tbody.innerHTML = '<tr><td colspan="' + cols + '" class="empty">页面资源加载不完整，请强制刷新（Ctrl+Shift+R）后重试</td></tr>';
      return;
    } else if (d.group === 'none') {
      window.LogsRender.renderExpanded(tbody, groups, T, tokCell);
    } else if (d.group === 'session') {
      window.LogsRender.renderSessions(tbody, groups, T, fmt, tokCell, { loadDetail: loadSessionDetail });
    } else {
      window.LogsRender.renderMerged(tbody, groups, T, fmt, tokCell);
    }
    // 表格重绘后刷新「可点击展开」状态（见 admin-logs-cellzoom.js）
    if (window.LogsCellZoom) window.LogsCellZoom.refresh(document.querySelector('.log-table'));
    // 取消会话锁定：从 URL 去掉 session 参数后重载
    const sessClear = document.getElementById('sess-clear');
    if (sessClear) sessClear.addEventListener('click', () => {
      const url = new URL(location.href);
      url.searchParams.delete('session');
      location.href = url.toString();
    });
    // 「查看全部会话明细」：一次性展开本页所有会话，便于滚动通读
    const expandAll = document.getElementById('log-expand-all');
    if (expandAll) expandAll.addEventListener('click', async () => {
      if (!window.LogsRender || !window.LogsRender.expandAllSessions || !window.LogsRender.collapseAllSessions) return;
      const anyClosed = Array.from(document.querySelectorAll('[data-sess-body]')).some(el => el.hidden);
      if (anyClosed) {
        expandAll.disabled = true;
        expandAll.textContent = '正在展开…';
        try { await window.LogsRender.expandAllSessions(tbody); } finally { expandAll.disabled = false; }
        expandAll.textContent = '收起全部会话明细';
      } else {
        window.LogsRender.collapseAllSessions(tbody);
        expandAll.textContent = '查看全部会话明细';
      }
    });
    // 合并查看按钮
    view.querySelectorAll('.grp-btn').forEach(btn => btn.addEventListener('click', () => {
      const v = btn.dataset.grp;
      if (v === logGroup) return;
      logGroup = v;
      loadLogs(1);
    }));
    // 分页
    const pager = document.getElementById('log-pager');
    if (d.pages > 1) {
      pager.innerHTML = `第 ${d.page} / ${d.pages} 页
        ${d.page > 1 ? '<a href="#" data-pg="1">首页</a> <a href="#" data-pg="' + (d.page - 1) + '">上一页</a>' : ''}
        ${d.page < d.pages ? '<a href="#" data-pg="' + (d.page + 1) + '">下一页</a>' : ''}
        <span style="margin-left:10px;">跳至 <input type="number" id="log-pg-go" min="1" max="${d.pages}" style="width:70px;padding:4px 6px;"> 页 <button class="btn ghost" type="button" id="log-pg-btn">跳转</button></span>`;
      pager.querySelectorAll('[data-pg]').forEach(a => a.addEventListener('click', ev => { ev.preventDefault(); loadLogs(+a.dataset.pg); }));
      const go = document.getElementById('log-pg-btn');
      if (go) go.addEventListener('click', () => {
        const n = parseInt(document.getElementById('log-pg-go').value, 10);
        if (n >= 1 && n <= d.pages) loadLogs(n);
      });
      const goInput = document.getElementById('log-pg-go');
      if (goInput) goInput.addEventListener('keydown', ev => { if (ev.key === 'Enter') { ev.preventDefault(); go && go.click(); } });
    }
    // 筛选表单
    document.getElementById('log-filter').addEventListener('submit', ev => {
      ev.preventDefault();
      logFilter = LogsFilterForm.read();
      loadLogs(1);
    });
    const reset = document.getElementById('f-reset');
    if (reset) reset.addEventListener('click', () => { logFilter = {}; loadLogs(1); });
    // 清理日志
    const purgeBtn = document.getElementById('btn-purge');
    if (purgeBtn) purgeBtn.addEventListener('click', async () => {
      const keep = prompt('保留最近多少天的日志？\n输入 0 表示全部清空，默认 7 天。', '7');
      if (keep === null) return;
      const days = parseInt(keep, 10);
      if (isNaN(days) || days < 0 || days > 365) { App.flash('请输入 0~365 之间的数字', true); return; }
      if (!confirm('确认清理日志？\n将删除 ' + days + ' 天之前的所有记录，不可恢复。')) return;
      try {
        const csrfResp = await fetch('/api/admin?route=csrf', { credentials: 'same-origin' });
        const csrfJson = await csrfResp.json();
        const token = csrfJson && csrfJson.data && csrfJson.data.token;
        if (!token) throw new Error('无法获取安全令牌，请刷新页面');
        const resp = await fetch('/api/admin?route=logs_purge', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'Accept': 'application/json', 'X-CSRF-Token': token },
          body: JSON.stringify({ keep_days: days }),
          credentials: 'same-origin',
        });
        const result = await resp.json();
        if (!resp.ok || !result.ok) throw new Error((result && result.error) || '清理失败（HTTP ' + resp.status + '）');
        // 字段名兜底：后端历史上只给 affected，前端曾读 deleted → 显示
        // 「已清理 undefined 条日志」。现在两边都给了，但这里仍做兜底，
        // 免得以后再改字段名时又出一句 undefined。
        const d = result.data || {};
        const n = (d.deleted !== undefined && d.deleted !== null) ? d.deleted
          : (d.affected !== undefined && d.affected !== null) ? d.affected : null;
        App.flash(n === null ? '日志清理完成' : ('已清理 ' + n + ' 条日志'));
        loadLogs(1);
      } catch (e) { App.flash(e.message || '清理失败', true); }
    });
  }

  /** 建标签骨架（日志列表 / 保留期）并加载列表；保留期读取失败不阻塞主列表。 */
  async function boot() {
    let lr;
    try { lr = await Api.call('/api/admin?route=log_retention_settings', {}, true); }
    catch (e) {
      lr = { log_retain_days: 7, balance_log_retain_days: 15, default_log_days: 7,
             default_balance_days: 15, min_days: 1, max_days: 3650 };
    }
    const tabs = AdminTabs.build([
      { id: 'list', label: '日志列表', html: '<div id="log-host"><div class="loading">加载中…</div></div>' },
      {
        id: 'retention', label: '保留期与清理',
        html: window.AdminLogsRetention ? AdminLogsRetention.card(lr) : '',
      },
    ]);
    view.innerHTML = tabs.html;
    tabs.bind();
    if (window.AdminLogsRetention) AdminLogsRetention.mount(view);
    loadLogs();
  }

  boot();
})();
