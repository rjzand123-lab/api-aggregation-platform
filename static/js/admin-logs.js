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
  let logGroup = 'none';

  async function loadLogs(page = 1) {
    view.innerHTML = '<div class="loading">加载中…</div>';
    const qs = ['group=' + logGroup];
    if (logFilter.source) qs.push('source=' + logFilter.source);
    if (logFilter.status !== undefined && logFilter.status !== null) qs.push('status=' + logFilter.status);
    if (logFilter.key) qs.push('key=' + logFilter.key);
    if (logFilter.q) qs.push('q=' + encodeURIComponent(logFilter.q));
    let d;
    try { d = await Api.call('/api/admin.php?route=logs&page=' + page + (qs.length ? '&' + qs.join('&') : '')); } catch (e) { return apiErr(e); }
    // 载荷落盘降级横幅（payload_alert=null 表示正常，不渲染）
    const payloadAlert = d.payload_alert
      ? `<div class="alert err" style="margin-bottom:16px;"><b>⚠️ 载荷落盘降级中</b>：请求体/上游响应体写文件失败，正文已回落数据库（超 2MB 自动分段存储，<b>不截断</b>）。<br>原因：${T(d.payload_alert.reason)} · 自 ${T(d.payload_alert.since)} · 已失败 ${+d.payload_alert.count} 次。文件恢复可写后会自动重新落盘并清除本提示。</div>`
      : '';
    // 载荷记录开关关闭：新记录不存请求体，列表里没有「查看请求」按钮，这里说明原因与开启位置
    const payloadOff = +d.payload_log === 1 ? ''
      : `<div class="notice info" style="margin-bottom:16px;">当前<b>请求载荷记录</b>处于关闭状态（系统设置 → 请求载荷记录）：
          新记录的请求体不会被保存，所以列表里没有「查看请求」按钮。需要回看某次对话上游实际收到的参数时，
          先在系统设置打开该开关，<b>之后的新请求</b>才会有载荷（历史记录无法补录）。</div>`;
    view.innerHTML = payloadOff + payloadAlert + `
      <div class="view-head"><h2>请求日志（${d.total} ${d.group === 'none' ? '条' : '组'}）</h2></div>
      <div class="card">
        <form id="log-filter" style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;">
          <div style="min-width:150px;"><label>API源</label><select name="source" id="f-source">
            <option value="0">全部</option>
            ${d.sources.map(s => '<option value="' + s.id + '"' + (logFilter.source == s.id ? ' selected' : '') + '>' + T(s.name) + '</option>').join('')}
          </select></div>
          <div style="min-width:130px;"><label>状态</label><select name="status" id="f-status">
            <option value="-1" ${logFilter.status === undefined ? 'selected' : ''}>全部</option>
            <option value="1" ${logFilter.status === 1 ? 'selected' : ''}>成功</option>
            <option value="0" ${logFilter.status === 0 ? 'selected' : ''}>失败</option>
          </select></div>
          <div style="min-width:140px;"><label>密钥</label><select name="key" id="f-key">
            <option value="0">全部</option>
            ${d.keys.map(k => '<option value="' + k.id + '"' + (logFilter.key == k.id ? ' selected' : '') + '>' + T(k.name) + '</option>').join('')}
          </select></div>
          <div style="min-width:130px;"><label>模型包含</label><input type="text" name="q" id="f-q" value="${T(logFilter.q || '')}"></div>
          <button class="btn" type="submit">筛选</button>
          ${Object.keys(logFilter).length ? '<button class="btn ghost" type="button" id="f-reset">重置</button>' : ''}
          <button class="btn ghost" style="margin-left:auto;" type="button" id="btn-purge">清理日志</button>
        </form>
        <div class="log-grpbar">
          <span class="hint">合并查看：</span>
          ${[['none', '展开'], ['10m', '每10分钟'], ['1h', '每1小时'], ['1d', '每天']].map(([v, t]) =>
            '<button type="button" class="btn ghost grp-btn' + (logGroup === v ? ' active' : '') + '" data-grp="' + v + '">' + t + '</button>').join('')}
        </div>
        <p class="hint" style="margin-top:10px;">${d.group === 'none'
          ? '逐条展示每次调用记录。可点上方按钮按时间窗口合并（同客户端 + 同模型 + 同窗口归为一行，点击可查看明细）。'
          : '按固定窗口合并：同客户端、同模型、同一窗口内的记录自动归为一行（点击可查看每次调用的密钥/状态等明细），避免重试/切换日志堆积。'}</p>
        <table style="margin-top:10px;">
          ${d.group === 'none'
            ? '<tr><th>接收时间</th><th>返回时间</th><th>客户端</th><th>源</th><th>密钥备注</th><th>模型</th><th>流</th><th>状态</th><th>码</th><th>耗时</th><th>输入 / 输出 / 缓存</th><th title="质量诊断：上游真实模型、是否裁剪、尝试次数、结束原因、响应状态、协议校验">诊断</th><th>错误</th><th>操作</th></tr>'
            : '<tr><th>时间段</th><th>耗时</th><th>Token</th></tr>'}
          <tbody id="log-rows"></tbody>
        </table>
        <div class="pager" id="log-pager"></div>
      </div>`;
    const tbody = document.getElementById('log-rows');
    const groups = d.groups || [];
    const cols = d.group === 'none' ? 11 : 3;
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
    } else {
      window.LogsRender.renderMerged(tbody, groups, T, fmt, tokCell);
    }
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
      const s = document.getElementById('f-source').value, st = document.getElementById('f-status').value,
            k = document.getElementById('f-key').value, q = document.getElementById('f-q').value.trim();
      logFilter = {};
      if (s !== '0') logFilter.source = s;
      if (st !== '-1') logFilter.status = +st;
      if (k !== '0') logFilter.key = k;
      if (q) logFilter.q = q;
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
        const csrfResp = await fetch('/api/admin.php?route=csrf', { credentials: 'same-origin' });
        const csrfJson = await csrfResp.json();
        const token = csrfJson && csrfJson.data && csrfJson.data.token;
        if (!token) throw new Error('无法获取安全令牌，请刷新页面');
        const resp = await fetch('/api/admin.php?route=logs_purge', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'Accept': 'application/json', 'X-CSRF-Token': token },
          body: JSON.stringify({ keep_days: days }),
          credentials: 'same-origin',
        });
        const result = await resp.json();
        if (!resp.ok || !result.ok) throw new Error((result && result.error) || '清理失败（HTTP ' + resp.status + '）');
        App.flash('已清理 ' + result.data.deleted + ' 条日志');
        loadLogs(1);
      } catch (e) { App.flash(e.message || '清理失败', true); }
    });
  }

  loadLogs();
})();
