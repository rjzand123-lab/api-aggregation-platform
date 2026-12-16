/* 请求日志 · 合并模式渲染（按时间窗口分组） */
'use strict';
{
  const prev = window.LogsRender || {};

  /**
   * 明细弹窗里单行的「查看请求」按钮。
   *
   * 为什么必须有（2026-11-23 用户反馈「载荷落盘了却看不到查看请求按钮」）：
   * 合并视图原来只渲染到「错误」列就结束，**没有操作列**，而载荷入口只存在于
   * 逐条视图（admin-logs-render.js 的 renderExpanded）。于是「按窗口合并」模式
   * 下，载荷明明已落盘（payload_path 有值），管理员却没有任何按钮可以打开它。
   *
   * 判据与逐条视图完全一致（has_payload 由后端按「有 payload_path 或库里有正文」
   * 计算），两处不会出现「逐条能看、合并不能看」的分叉。
   */
  /** 错误列：默认收起、固定高度，与逐条视图同一形态（窄屏/手机上不被撑高） */
  function errCell(i, T) {
    const err = String(i.error_message || '');
    if (err === '') return '<td class="muted">—</td>';
    const head = err.split('\n')[0].slice(0, 80);
    return '<td style="max-width:420px;">'
      + '<details class="log-err"><summary title="点击展开完整报错">'
      + T(head) + (err.length > head.length ? '…' : '')
      + '</summary><pre class="log-err-body">' + T(err) + '</pre></details></td>';
  }

  function payloadCell(i, T) {
    const has = +i.has_payload === 1 || (i.request_body && i.request_body !== '');
    return has
      ? '<button class="btn ghost log-view-btn" data-log-id="' + (+i.id) + '">查看请求</button>'
      : '<span class="muted">—</span>';
  }

  function renderMerged(tbody, groups, T, fmt, tokCell) {
    tbody.innerHTML = groups.map(g => {
      const totalMs = g.items.reduce((a, i) => a + (+i.response_ms || 0), 0);
      const sumTok = g.items.reduce((a, i) => [a[0] + (+i.prompt_tokens || 0), a[1] + (+i.completion_tokens || 0), a[2] + (+i.cached_tokens || 0)], [0, 0, 0]);
      // 进行中（status=2）既不算成功也不算失败，必须单独计（见 admin-logs-status.js）
      const pendN = g.items.filter(i => window.LogsStatus && window.LogsStatus.isPending(i.status)).length;
      const failN = g.items.filter(i => +i.status === 0).length;
      const okN = g.items.filter(i => +i.status === 1).length;
      const statusBadge = failN === 0 && pendN === 0
        ? '<span class="badge ok">成功 ' + fmt(okN) + '</span>'
        : okN === 0 && pendN === 0
          ? '<span class="badge err">失败 ' + fmt(failN) + '</span>'
          : '<span class="badge warn">成功 ' + fmt(okN) + ' / 失败 ' + fmt(failN) + (pendN ? ' / 进行中 ' + fmt(pendN) : '') + '</span>';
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
            <tr><th>接收时间</th><th>返回时间</th><th>客户端</th><th>源</th><th>密钥备注</th><th title="最终认定的客户端 IP；出现「可疑」表示客户端自己带了转发头">请求 IP</th><th>模型</th><th>流</th><th>状态</th><th>码</th><th>耗时</th><th>Token</th><th>诊断</th><th>错误</th><th>操作</th></tr>
            ${items.map(i => `
              <tr>
                <td class="mono" title="收到请求的时刻">${T(i.requested_at || i.created_at)}</td>
                <td class="mono" title="写入日志的时刻（含上游响应+排队延迟）">${T(i.created_at)}</td>
                <td>${T(i.client_name || '-')}</td>
                <td>${T(i.source_name || '-')}</td>
                <td>${T(i.source_key_note || '-')}</td>
                <td class="mono" title="${T(i.client_ip_forwarded ? '代理头：' + i.client_ip_forwarded : '')}">${T(i.client_ip || '-')}${+i.proxy_suspected ? ' <span class="badge warn">可疑</span>' : ''}</td>
                <td class="mono">${T(i.model)}</td>
                <td>${+i.stream ? '✓' : '—'}</td>
                <td>${(window.LogsStatus ? window.LogsStatus.badge(i.status) : (+i.status ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>'))}</td>
                <td>${+i.status_code}</td>
                <td title="上游耗时 ${+i.response_ms}ms｜首字 ${+i.ttft_ms >= 0 ? (+i.ttft_ms + 'ms') : '非流式/未捕获'}">${+i.response_ms}ms${+i.ttft_ms >= 0 ? ` <span class="muted">(首字 ${+i.ttft_ms}ms)</span>` : ''}</td>
                <td class="mono">${tokCell(i)}</td>
                ${window.LogsDiag ? window.LogsDiag.cell(i, T) : '<td class="muted">—</td>'}
                ${errCell(i, T)}
                <td>${payloadCell(i, T)}</td>
              </tr>`).join('')}
          </table>
        </div>`);
      // 明细弹窗里的「查看请求」：复用逐条视图同一个 openPayload（含大载荷预览、
      // 复制、下载），不另写一套，避免两处行为不一致。
      // 用 document 查询而不是 modal 返回值：App.modal 只返回 close 函数，不给 DOM 引用。
      document.querySelectorAll('.modal .log-view-btn').forEach(btn => {
        btn.addEventListener('click', () => {
          if (window.LogsRender && window.LogsRender.openPayload) {
            window.LogsRender.openPayload(+btn.dataset.logId, btn);
          }
        });
      });
    }));
  }

  window.LogsRender = { ...prev, renderMerged };
}
