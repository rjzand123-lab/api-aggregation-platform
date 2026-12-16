/* 请求日志 · 会话折叠渲染（group=session：一段对话一行，可展开看每次调用）。
   折叠键是 session_fp（后端下发），空串归到「未识别会话」。 */
'use strict';
{
  const prev = window.LogsRender || {};

  /**
   * 会话展示名：有指纹显示前 8 位；没有则标「无会话ID」。
   *
   * 空指纹是升级前的老记录与无 messages 的探测请求，它们合并成一组，
   * 后端只取最近若干条，组标题下方说明。
   */
  function sessLabel(fp) {
    return fp ? fp.slice(0, 8) : '无会话ID';
  }

  /** 单次调用的简表行（会话展开后显示，列比逐条视图精简） */
  function callRow(i, T, tokCell) {
    const err = String(i.error_message || '');
    // 报错默认收起：固定高度 + 点击展开，避免超长报错把整页撑高
    const errCell = err === '' ? '<span class="muted">—</span>'
      : '<details class="log-err"><summary>' + T(err.slice(0, 60)) + (err.length > 60 ? '…' : '')
        + '</summary><pre class="log-err-body">' + T(err) + '</pre></details>';
    const hasBody = +i.has_payload === 1;
    return `<tr>
      <td class="mono" title="${T(i.recv_at || i.requested_at || i.created_at)}">${T(String(i.recv_at || i.requested_at || i.created_at || '').slice(11) || '-')}</td>
      <td>${T(i.source_name || '-')}</td>
      <td class="mono">${T(i.model)}</td>
      <td>${+i.stream ? '✓' : '—'}</td>
      <td>${(window.LogsStatus ? window.LogsStatus.badge(i.status) : (+i.status ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>'))}</td>
      <td>${+i.status_code}</td>
      <td>${+i.response_ms}ms</td>
      <td class="mono">${tokCell(i)}</td>
      <td>${errCell}</td>
      <td>${hasBody ? '<button class="btn ghost log-view-btn" data-log-id="' + (+i.id) + '">查看请求</button>' : '<span class="muted">—</span>'}</td>
    </tr>`;
  }

  function renderSessions(tbody, groups, T, fmt, tokCell) {
    tbody.innerHTML = groups.map((g, gi) => {
      const items = g.items.slice().reverse();
      const first = items[0];
      const fp = g.session_fp || '';
      // 进行中（status=2）单列：既不是成功也不是失败，算进任一边都会误导
      const pendN = items.filter(i => window.LogsStatus && window.LogsStatus.isPending(i.status)).length;
      const failN = items.filter(i => +i.status === 0).length;
      const okN = items.filter(i => +i.status === 1).length;
      const statusBadge = failN === 0 && pendN === 0
        ? '<span class="badge ok">全部成功</span>'
        : okN === 0 && pendN === 0
          ? '<span class="badge err">全部失败</span>'
          : '<span class="badge warn">成功 ' + fmt(okN) + ' / 失败 ' + fmt(failN) + (pendN ? ' / 进行中 ' + fmt(pendN) : '') + '</span>';
      const models = Array.from(new Set(items.map(i => i.model).filter(Boolean))).join(' / ');
      const sources = Array.from(new Set(items.map(i => i.source_name).filter(Boolean))).join(' / ');
      const times = items.map(i => i.recv_at || i.created_at).filter(Boolean).sort();
      const span = times.length ? times[0] + ' ~ ' + times[times.length - 1].slice(11) : '-';
      return `<tr class="log-sess" data-sess="${T(fp)}">
        <td class="mono"><strong>${T(sessLabel(fp))}</strong>
          ${fp ? '<a href="#" class="muted" data-sess-only="' + T(fp) + '" title="只看这段对话的全部请求" style="margin-left:6px;font-size:var(--fs-1, 11px);">只看</a>' : ''}
          ${g.capped ? '<div class="muted" style="font-size:var(--fs-1, 11px);">升级前老记录，仅显示最近 ' + (+g.capped) + ' 条</div>' : ''}
          ${fp ? '<div class="muted" style="font-size:var(--fs-1, 11px);">消息数 ' + (+first.session_msg_count || 0) + '</div>' : ''}</td>
        <td class="mono">${fmt(items.length)}</td>
        <td class="mono" style="white-space:nowrap;">${T(span)}</td>
        <td>${T(models || '-')}<div class="muted" style="font-size:var(--fs-1, 11px);">${T(sources || '-')}</div></td>
        <td>${statusBadge}</td>
        <td>${items.length > 1
          ? '<button class="btn ghost" type="button" data-sess-toggle="' + gi + '">展开 ' + fmt(items.length) + ' 条</button>'
          : '<span class="muted">—</span>'}</td>
      </tr>
      <tr data-sess-body="${gi}" hidden><td colspan="6" style="padding:0 0 8px;">
        <table style="margin:0;">
          <tr><th>接收时间</th><th>源</th><th>模型</th><th>流</th><th>状态</th><th>码</th><th>耗时</th><th>Token</th><th>错误</th><th>操作</th></tr>
          ${items.map(i => callRow(i, T, tokCell)).join('')}
        </table>
      </td></tr>`;
    }).join('');

    tbody.querySelectorAll('[data-sess-toggle]').forEach(btn => btn.addEventListener('click', () => {
      const body = tbody.querySelector('[data-sess-body="' + btn.dataset.sessToggle + '"]');
      if (!body) return;
      body.hidden = !body.hidden;
      btn.textContent = body.hidden ? '展开' : '收起';
    }));
    // 「只看」：把该会话指纹写进 URL 并重载列表，等价于按会话筛选
    tbody.querySelectorAll('[data-sess-only]').forEach(a => a.addEventListener('click', ev => {
      ev.preventDefault();
      const fp = a.dataset.sessOnly;
      const url = new URL(location.href);
      url.searchParams.set('session', fp);
      location.href = url.toString();
    }));
    tbody.querySelectorAll('.log-view-btn').forEach(btn => btn.addEventListener('click', () => {
      if (window.LogsRender && window.LogsRender.openPayload) {
        window.LogsRender.openPayload(+btn.dataset.logId, btn);
      }
    }));
  }

  window.LogsRender = { ...prev, renderSessions };
}
