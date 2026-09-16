/* 请求日志 · 展开模式渲染（逐条明细） */
'use strict';
{
  function renderExpanded(tbody, groups, T, tokCell) {
    tbody.innerHTML = groups.map(g => {
      const i = g.items[0];
      const hasBody = i.request_body && i.request_body !== '';
      return `
      <tr>
        <td class="mono" title="收到请求的时刻">${T(i.requested_at || i.created_at)}</td>
        <td class="mono" title="写入日志的时刻（含上游响应+排队延迟）">${T(i.created_at)}</td>
        <td>${T(i.client_name || '-')}</td>
        <td>${T(i.source_name || '-')}</td>
        <td>${T(i.source_key_note || '-')}</td>
        <td class="mono">${T(i.model)}</td>
        <td>${+i.stream ? '✓' : '—'}</td>
        <td>${+i.status ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>'}</td>
        <td>${+i.status_code}</td>
        <td>${+i.response_ms}ms</td>
        <td class="mono">${tokCell(i)}</td>
        <td class="muted" style="max-width:200px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;" title="${T(i.error_message)}">${T(i.error_message)}</td>
        <td>${hasBody ? '<button class="btn ghost log-view-btn" data-body-idx="' + (groups.indexOf(g)) + '">查看请求</button>' : '<span class="muted">—</span>'}</td>
      </tr>`;
    }).join('');
    // 展开模式：「查看请求」按钮 → 弹窗展示原始 JSON
    tbody.querySelectorAll('.log-view-btn').forEach(btn => {
      btn.addEventListener('click', () => {
        const idx = +btn.dataset.bodyIdx;
        const body = groups[idx]?.items[0]?.request_body;
        if (!body) return;
        let json;
        try { json = JSON.stringify(JSON.parse(body), null, 2); } catch { json = body; }
        App.modal(`
          <div class="modal modal-wide">
            <button class="modal-close" data-close>×</button>
            <h3>请求体（原始 JSON）</h3>
            <p class="modal-sub">这是网关转发给上游的完整请求体，可用来确认上游实际收到了什么参数</p>
            <pre style="white-space:pre-wrap;word-break:break-all;font-size:13px;line-height:1.5;max-height:70vh;overflow:auto;background:#1e1e1e;color:#d4d4d4;padding:16px;border-radius:6px;">${T(json)}</pre>
          </div>`);
      });
    });
  }

  window.LogsRender = { renderExpanded };
}
