/* 请求日志 · 合并模式渲染（按时间窗口分组） */
'use strict';
{
  const prev = window.LogsRender || {};

  function renderMerged(tbody, groups, T, fmt, tokCell) {
    tbody.innerHTML = groups.map(g => {
      const totalMs = g.items.reduce((a, i) => a + (+i.response_ms || 0), 0);
      const sumTok = g.items.reduce((a, i) => [a[0] + (+i.prompt_tokens || 0), a[1] + (+i.completion_tokens || 0), a[2] + (+i.cached_tokens || 0)], [0, 0, 0]);
      const failN = g.items.filter(i => !+i.status).length;
      const okN = g.items.length - failN;
      const statusBadge = failN === 0
        ? '<span class="badge ok">成功 ' + fmt(g.items.length) + '</span>'
        : okN === 0
          ? '<span class="badge err">失败 ' + fmt(failN) + '</span>'
          : '<span class="badge warn">成功 ' + fmt(okN) + ' / 失败 ' + fmt(failN) + '</span>';
      return `
      <tr class="log-group" data-gid="${g.items[0].id}" style="cursor:pointer;">
        <td title="点击查看明细">${T(g.start)} ~ ${T(g.end)} ${statusBadge}</td>
        <td class="mono">${fmt(totalMs)}ms</td>
        <td class="mono" title="输入/输出/命中缓存">${sumTok.map(fmt).join(' / ')}</td>
      </tr>`;
    }).join('');
    tbody.querySelectorAll('.log-group').forEach(tr => tr.addEventListener('click', () => {
      const g = groups.find(x => x.items[0].id === +tr.dataset.gid);
      if (!g) return;
      const items = g.items.slice().reverse();
      App.modal(`
        <div class="modal modal-wide">
          <button class="modal-close" data-close>×</button>
          <h3>请求明细（${T(g.items[0].client_name || '-')} · ${T(g.items[0].model)}）</h3>
          <p class="modal-sub">共 ${items.length} 次尝试（${T(g.start)} ~ ${T(g.end)}），按时间正序排列，成功与失败均列出</p>
          <table>
            <tr><th>接收时间</th><th>返回时间</th><th>客户端</th><th>源</th><th>密钥备注</th><th>模型</th><th>流</th><th>状态</th><th>码</th><th>耗时</th><th>Token</th><th>诊断</th><th>错误</th></tr>
            ${items.map(i => `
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
                <td title="上游耗时 ${+i.response_ms}ms｜首字 ${+i.ttft_ms >= 0 ? (+i.ttft_ms + 'ms') : '非流式/未捕获'}">${+i.response_ms}ms${+i.ttft_ms >= 0 ? ` <span class="muted">(首字 ${+i.ttft_ms}ms)</span>` : ''}</td>
                <td class="mono">${tokCell(i)}</td>
                ${window.LogsDiag ? window.LogsDiag.cell(i, T) : '<td class="muted">—</td>'}
                <td class="muted" style="max-width:420px;white-space:pre-wrap;word-break:break-word;line-height:1.55;" title="${T(i.error_message)}">${T(i.error_message)}</td>
              </tr>`).join('')}
          </table>
        </div>`);
    }));
  }

  window.LogsRender = { ...prev, renderMerged };
}
