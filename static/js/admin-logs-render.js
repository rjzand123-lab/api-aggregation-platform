/* 请求日志 · 展开模式渲染：只把日志行拼成 <tr>。
   载荷读取/美化/复制/下载全在 admin-logs-payload-modal.js（性能约束见其文件头）。
   载荷优先读 runtime/logs/payload/ 文件，缺失时回落库内正文（可能已被截断）。 */
'use strict';
{

  /* 请求 IP 列：首行认定 IP，次行直连来源，仅「疑似套代理」时才铺代理头。
     是否可疑由后端 proxy_suspected 决定，前端不重复判断（口径只有一处）。 */
  function ipCell(i, T) {
    if (!i.client_ip) return '<td class="muted">—</td>';
    const direct = i.client_ip_direct && i.client_ip_direct !== i.client_ip
      ? '<div class="muted mono" style="font-size:var(--fs-1, 11px);" title="直连来源（frpc/nginx 地址）">← ' + T(i.client_ip_direct) + '</div>'
      : '';
    const fwd = +i.proxy_suspected
      ? '<div class="muted mono" style="font-size:var(--fs-1, 11px);max-width:220px;white-space:pre-wrap;word-break:break-all;" title="客户端/代理声明的 X-Forwarded-For 原文">头：' + T(i.client_ip_forwarded) + '</div>'
      : '';
    const warn = +i.proxy_suspected
      ? ' <span class="badge warn" title="代理头最左一跳与认定 IP 不一致：客户端自己带了转发头，疑似用代理换 IP">可疑</span>'
      : '';
    return '<td class="mono" title="最终认定的客户端 IP（限速键同源）">' + T(i.client_ip) + warn + direct + fwd + '</td>';
  }

  /* 错误列：默认收起、点开看全文。上游报错常有几百行，铺开会把整页撑高。 */
  function errCell(i, T) {
    const err = String(i.error_message || '');
    if (err === '') return '<td class="muted">—</td>';
    const head = err.split('\n')[0].slice(0, 80);
    return '<td style="max-width:420px;">'
      + '<details class="log-err"><summary title="点击展开完整报错">'
      + T(head) + (err.length > head.length ? '…' : '')
      + '</summary><pre class="log-err-body">' + T(err) + '</pre></details></td>';
  }

  /**
   * 会话 ID 单元格：列表上直接可见（不再只藏在折叠分组的标题里）。
   *
   * 空值明确写「无」，不显示空白——否则会被当成「字段没渲染」。
   */
  function sessCell(i, T) {
    const fp = String(i.session_fp || '');
    if (fp === '') return '<span class="muted" title="升级前的老记录或探测请求，当时没有落会话标识">无</span>';
    return '<a href="#" class="sess-link" data-sess-only="' + T(fp) + '" title="会话 ' + T(fp) + '（消息 ' + (+i.session_msg_count || 0) + ' 条）— 点击只看这段对话">'
      + T(fp.slice(0, 8)) + '</a>';
  }

  /** 时间列分两行：上行日期、下行时分秒。列宽不用加宽，跨天也分得清 */
  function timeCellHtml(v) {
    const s = String(v || '');
    if (s === '') return '-';
    // "2026-12-16 13:04:06" → 日期 "12-16" + 时间 "13:04:06"；年份在 title 里
    return s.length > 16
      ? '<span style="display:block;">' + s.slice(5, 10) + '</span><span style="display:block;">' + s.slice(11, 19) + '</span>'
      : s;
  }

  function renderExpanded(tbody, groups, T, tokCell) {
    tbody.innerHTML = groups.map(g => {
      const i = g.items[0];
      const hasBody = +i.has_payload === 1 || (i.request_body && i.request_body !== '');
      return `
      <tr>
        <td class="mono col-time" title="接收 ${T(i.recv_at || '-')} → 发送上游 ${T(i.sent_at || '-')} → 上游返回 ${T(i.resp_at || '-')}">${timeCellHtml(i.recv_at || i.requested_at || i.created_at)}</td>
        <td class="mono col-back" title="写入日志的时刻（含上游响应+排队延迟）：${T(i.created_at || '-')}">${timeCellHtml(i.created_at)}</td>
        <td>${T(i.client_name || '-')}</td>
        <td>${T(i.source_name || '-')}</td>
        <td>${T(i.source_key_note || '-')}</td>
        ${ipCell(i, T)}
        <td class="mono">${sessCell(i, T)}</td>
        <td class="mono">${T(i.model)}</td>
        ${window.LogsParams ? window.LogsParams.cell(i, T) : '<td class="muted">—</td>'}
        <td>${+i.stream ? '✓' : '—'}</td>
        <td>${(window.LogsStatus ? window.LogsStatus.badge(i.status) : (+i.status ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>'))}</td>
        <td>${+i.status_code}</td>
        <td title="上游耗时 ${+i.response_ms}ms｜首字 ${+i.ttft_ms >= 0 ? (+i.ttft_ms + 'ms') : '非流式/未捕获'}（前段开销 = 发送上游 − 接收，见首列提示）">${+i.response_ms}ms${+i.ttft_ms >= 0 ? ` <span class="muted">(首字 ${+i.ttft_ms}ms)</span>` : ''}</td>
        <td class="mono">${tokCell(i)}</td>
        ${window.LogsDiag ? window.LogsDiag.cell(i, T) : '<td class="muted">—</td>'}
        ${errCell(i, T)}
        <td>${hasBody ? '<button class="btn ghost log-view-btn" data-log-id="' + (+i.id) + '">查看请求</button>' : '<span class="muted">—</span>'}</td>
      </tr>`;
    }).join('');
    tbody.querySelectorAll('.log-view-btn').forEach(btn => {
      // 载荷弹窗由 admin-logs-payload-modal.js 提供，经 window.LogsRender 取：
      // 它是另一个文件里的函数，本文件不持有它（加载顺序无关，点击时才取）。
      btn.addEventListener('click', () => window.LogsRender.openPayload(+btn.dataset.logId, btn));
    });
    // 会话 ID 链接：锁定到该会话（与折叠分组里的「只看」同一个 URL 参数）
    tbody.querySelectorAll('[data-sess-only]').forEach(a => a.addEventListener('click', ev => {
      ev.preventDefault();
      const url = new URL(location.href);
      url.searchParams.set('session', a.dataset.sessOnly);
      location.href = url.toString();
    }));
  }

  // 只挂 renderExpanded：openPayload 已随载荷弹窗迁到 admin-logs-payload-modal.js，
  // 它自己挂到同一个 window.LogsRender 上；这里若再展开写一遍，会把那边挂的
  // openPayload 覆盖成 undefined（合并视图的明细弹窗就点不开了）。
  window.LogsRender = { ...(window.LogsRender || {}), renderExpanded };
}