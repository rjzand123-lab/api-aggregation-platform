/* 请求日志 · 会话折叠渲染（group=session：一段对话一行，可展开看每次调用）。
   折叠键是 session_fp（后端下发），空串归到「未识别会话」。 */
'use strict';
{
  const prev = window.LogsRender || {};

  /** 会话展示名：有指纹显示前 8 位；空指纹归为「无会话ID」。 */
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

  function renderSessions(tbody, groups, T, fmt, tokCell, opts) {
    const loadDetail = (opts && opts.loadDetail) || null;
    tbody.innerHTML = groups.map((g, gi) => {
      const fp = g.session_fp || '';
      // 列表接口只返回会话摘要；展开时才按需拉取该会话明细，避免首屏一次取回数百行。
      const count = +g.count || 0;
      const pendN = +g.pending || 0;
      const failN = +g.fail || 0;
      const okN = +g.ok || 0;
      const statusBadge = failN === 0 && pendN === 0
        ? '<span class="badge ok">全部成功</span>'
        : okN === 0 && pendN === 0
          ? '<span class="badge err">全部失败</span>'
          : '<span class="badge warn">成功 ' + fmt(okN) + ' / 失败 ' + fmt(failN) + (pendN ? ' / 进行中 ' + fmt(pendN) : '') + '</span>';
      const models = (g.models || []).join(' / ');
      const sources = (g.sources || []).join(' / ');
      const firstAt = g.first_at || '';
      const lastAt = g.last_at || '';
      const span = firstAt ? firstAt + ' ~ ' + lastAt.slice(11) : '-';
      return `<tr class="log-sess" data-sess="${T(fp)}">
        <td class="mono"><strong>${T(sessLabel(fp))}</strong>
          ${fp ? '<a href="#" class="muted" data-sess-only="' + T(fp) + '" title="只看这段对话的全部请求" style="margin-left:6px;font-size:var(--fs-1, 11px);">只看</a>' : ''}
          ${g.capped ? '<div class="muted" style="font-size:var(--fs-1, 11px);">升级前老记录，仅显示最近 ' + (+g.capped) + ' 条</div>' : ''}
          ${fp ? '<div class="muted" style="font-size:var(--fs-1, 11px);">消息数 ' + (+g.msg_count || 0) + '</div>' : ''}</td>
        <td class="mono">${fmt(count)}</td>
        <td class="mono" style="white-space:nowrap;">${T(span)}</td>
        <td>${T(models || '-')}<div class="muted" style="font-size:var(--fs-1, 11px);">${T(sources || '-')}</div></td>
        <td>${statusBadge}</td>
        <td>${count > 1
          ? '<button class="btn ghost" type="button" data-sess-toggle="' + gi + '" data-sess-fp="' + T(fp) + '" data-sess-label="展开 ' + fmt(count) + ' 条">展开 ' + fmt(count) + ' 条</button>'
          : '<span class="muted">—</span>'}</td>
      </tr>
      <tr data-sess-body="${gi}" hidden><td colspan="6" style="padding:0 0 8px;">
        <div class="muted" style="padding:8px;">加载中…</div>
      </td></tr>`;
    }).join('');

    async function toggleSession(btn, forceOpen) {
      const body = tbody.querySelector('[data-sess-body="' + btn.dataset.sessToggle + '"]');
      if (!body) return;
      if ((forceOpen || body.hidden) && !body.dataset.loaded) {
        if (!loadDetail) return;
        const label = btn.dataset.sessLabel || btn.textContent;
        btn.disabled = true;
        btn.textContent = '加载中…';
        try {
          const items = (await loadDetail(btn.dataset.sessFp || '')).slice().reverse();
          body.innerHTML = '<table style="margin:0;">'
            + '<tr><th>接收时间</th><th>源</th><th>模型</th><th>流</th><th>状态</th><th>码</th><th>耗时</th><th>Token</th><th>错误</th><th>操作</th></tr>'
            + items.map(i => callRow(i, T, tokCell)).join('') + '</table>';
          body.dataset.loaded = '1';
          bindSessionLinks(body);
        } catch (e) {
          btn.disabled = false;
          btn.textContent = label;
          body.innerHTML = '<div class="muted" style="padding:8px;">明细加载失败：' + T((e && e.message) || e) + '</div>';
          return;
        }
        btn.disabled = false;
        btn.textContent = label;
      }
      body.hidden = forceOpen ? false : !body.hidden;
      btn.textContent = body.hidden ? (btn.dataset.sessLabel || '展开') : '收起';
    }
    tbody.__sessToggle = toggleSession;
    tbody.querySelectorAll('[data-sess-toggle]').forEach(btn => btn.addEventListener('click', () => toggleSession(btn)));
    bindSessionLinks(tbody);
  }

  /** 「查看全部会话明细」：顺序展开本页每个会话，避免一次并发几十个明细请求 */
  async function expandAllSessions(tbody) {
    if (!tbody || !tbody.__sessToggle) return 0;
    const btns = Array.from(tbody.querySelectorAll('[data-sess-toggle]')).filter(btn => {
      const body = tbody.querySelector('[data-sess-body="' + btn.dataset.sessToggle + '"]');
      return body && body.hidden;
    });
    for (const btn of btns) {
      // 已经点一次就展开的会话不再重复点：forceOpen 只保证「展开」不因二次触发收起
      await tbody.__sessToggle(btn, true);
    }
    return btns.length;
  }

  /** 收起本页全部会话明细（已加载的内容保留在 DOM 里，再展开不重复请求） */
  function collapseAllSessions(tbody) {
    if (!tbody) return;
    tbody.querySelectorAll('[data-sess-body]').forEach(el => { el.hidden = true; });
    tbody.querySelectorAll('[data-sess-toggle]').forEach(btn => {
      btn.disabled = false;
      btn.textContent = btn.dataset.sessLabel || '展开';
    });
  }

  function bindSessionLinks(root) {
    // 「只看」：把该会话指纹写进 URL 并重载列表，等价于按会话筛选
    root.querySelectorAll('[data-sess-only]').forEach(a => a.addEventListener('click', ev => {
      ev.preventDefault();
      const fp = a.dataset.sessOnly;
      const url = new URL(location.href);
      url.searchParams.set('session', fp);
      location.href = url.toString();
    }));
    root.querySelectorAll('.log-view-btn').forEach(btn => btn.addEventListener('click', () => {
      if (window.LogsRender && window.LogsRender.openPayload) {
        window.LogsRender.openPayload(+btn.dataset.logId, btn);
      }
    }));
  }

  window.LogsRender = { ...prev, renderSessions, expandAllSessions, collapseAllSessions };
}