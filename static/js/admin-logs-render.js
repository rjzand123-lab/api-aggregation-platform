/* 请求日志 · 展开模式渲染（逐条明细）
 *
 * 「查看请求」→ 按需读取载荷：runtime/logs/payload/ 文件优先（完整未截断），
 * 文件缺失/老数据回落库内正文（可能已被 65535 截断）。
 *
 * 本文件只负责把日志行拼成 <tr>（逐条明细一行）；载荷弹窗本身——
 * 读取、美化、预览截断、对话视图/原始 JSON 切换、复制与下载——在
 * admin-logs-payload-modal.js，这里只挂按钮并调用它的 openPayload。
 *
 * 性能约束（重要，勿回退）：载荷常有数 MB，只渲染预览、完整内容走
 * 「复制全文 / 下载」，详见 admin-logs-payload-modal.js 文件头。
 */
'use strict';
{

  function renderExpanded(tbody, groups, T, tokCell) {
    tbody.innerHTML = groups.map(g => {
      const i = g.items[0];
      const hasBody = +i.has_payload === 1 || (i.request_body && i.request_body !== '');
      return `
      <tr>
        <td class="mono" title="接收 ${T(i.recv_at || '-')} → 发送上游 ${T(i.sent_at || '-')} → 上游返回 ${T(i.resp_at || '-')}">${T(i.recv_at || i.requested_at || i.created_at)}</td>
        <td class="mono" title="写入日志的时刻（含上游响应+排队延迟）">${T(i.created_at)}</td>
        <td>${T(i.client_name || '-')}</td>
        <td>${T(i.source_name || '-')}</td>
        <td>${T(i.source_key_note || '-')}</td>
        <td class="mono">${T(i.model)}</td>
        <td>${+i.stream ? '✓' : '—'}</td>
        <td>${+i.status ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>'}</td>
        <td>${+i.status_code}</td>
        <td title="上游耗时 ${+i.response_ms}ms｜首字 ${+i.ttft_ms >= 0 ? (+i.ttft_ms + 'ms') : '非流式/未捕获'}（前段开销 = 发送上游 − 接收，见首列提示）">${+i.response_ms}ms${+i.ttft_ms >= 0 ? ` <span class="muted">(首字 ${+i.ttft_ms}ms)</span>` : ''}</td>
        <td class="mono">${tokCell(i)}</td>
        ${window.LogsDiag ? window.LogsDiag.cell(i, T) : '<td class="muted">—</td>'}
        <td class="muted" style="max-width:420px;white-space:pre-wrap;word-break:break-word;line-height:1.55;" title="${T(i.error_message)}">${T(i.error_message)}</td>
        <td>${hasBody ? '<button class="btn ghost log-view-btn" data-log-id="' + (+i.id) + '">查看请求</button>' : '<span class="muted">—</span>'}</td>
      </tr>`;
    }).join('');
    tbody.querySelectorAll('.log-view-btn').forEach(btn => {
      // 载荷弹窗由 admin-logs-payload-modal.js 提供，经 window.LogsRender 取：
      // 它是另一个文件里的函数，本文件不持有它（加载顺序无关，点击时才取）。
      btn.addEventListener('click', () => window.LogsRender.openPayload(+btn.dataset.logId, btn));
    });
  }

  // 只挂 renderExpanded：openPayload 已随载荷弹窗迁到 admin-logs-payload-modal.js，
  // 它自己挂到同一个 window.LogsRender 上；这里若再展开写一遍，会把那边挂的
  // openPayload 覆盖成 undefined（合并视图的明细弹窗就点不开了）。
  window.LogsRender = { ...(window.LogsRender || {}), renderExpanded };
}