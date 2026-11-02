/* 请求日志 · 展开模式渲染（逐条明细） */
'use strict';
{
  /* 「查看请求」→ 按需读取载荷（完整未截断：runtime/logs/payload/ 文件；老数据/降级：库内截断正文） */
  async function openPayload(logId, btn) {
    btn.disabled = true;
    let d;
    try {
      d = await Api.call('/api/admin.php?route=log_payload&id=' + logId);
    } catch (e) {
      btn.disabled = false;
      App.flash((e && e.message) || '读取载荷失败', true);
      return;
    }
    if (d.source === 'none') {
      btn.disabled = false;
      App.flash('该记录没有载荷（未记录请求体/上游响应）', true);
      return;
    }
    const srcNote =
      d.source === 'file' ? '载荷文件（runtime/logs/payload/，完整未截断）'
      : d.source === 'db_fallback' ? '载荷文件已清理，回落数据库（可能已截断）'
      : d.source === 'db' && d.truncated ? '数据库老数据（正文已按 65535 截断，尾部参数丢失）'
      : '数据库老数据（未截断）';
    const fmt = raw => {
      if (raw === null || raw === undefined) return '（无）';
      let s;
      try { s = JSON.stringify(JSON.parse(raw), null, 2); } catch { s = raw; }
      return s;
    };
    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>请求载荷</h3>
        <p class="modal-sub">${App.esc(srcNote)}。这是网关转发给上游的完整请求体与上游返回的错误体，可确认上游实际收到的参数（thinking/temperature 等在 JSON 尾部）。</p>
        <h4 style="margin:10px 0 4px;">请求体（原始 JSON）</h4>
        <pre style="white-space:pre-wrap;word-break:break-all;font-size:13px;line-height:1.5;max-height:45vh;overflow:auto;background:#1e1e1e;color:#d4d4d4;padding:16px;border-radius:6px;">${App.esc(fmt(d.request_body))}</pre>
        <h4 style="margin:10px 0 4px;">上游错误体</h4>
        <pre style="white-space:pre-wrap;word-break:break-all;font-size:13px;line-height:1.5;max-height:35vh;overflow:auto;background:#1e1e1e;color:#d4d4d4;padding:16px;border-radius:6px;">${App.esc(fmt(d.upstream_error))}</pre>
      </div>`);
    btn.disabled = false;
  }

  function renderExpanded(tbody, groups, T, tokCell) {
    tbody.innerHTML = groups.map(g => {
      const i = g.items[0];
      const hasBody = +i.has_payload === 1 || (i.request_body && i.request_body !== '');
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
        <td>${hasBody ? '<button class="btn ghost log-view-btn" data-log-id="' + (+i.id) + '">查看请求</button>' : '<span class="muted">—</span>'}</td>
      </tr>`;
    }).join('');
    tbody.querySelectorAll('.log-view-btn').forEach(btn => {
      btn.addEventListener('click', () => openPayload(+btn.dataset.logId, btn));
    });
  }

  window.LogsRender = { renderExpanded };
}
