/* 请求日志 · 会话折叠渲染（group=session：一段对话一行，点「查看明细」弹窗看每次调用）。
   折叠键是 session_fp（后端下发），空串归到「未识别会话」。 */
'use strict';
{
  const prev = window.LogsRender || {};

  /** 会话展示名：有指纹显示前 8 位；空指纹归为「无会话ID」。 */
  function sessLabel(fp) {
    return fp ? fp.slice(0, 8) : '无会话ID';
  }

  /** 明细弹窗里单次调用的行：列比逐条视图精简，错误默认收起 */
  function callRow(i, T, tokCell) {
    const err = String(i.error_message || '');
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
    tbody.innerHTML = groups.map((g) => {
      const fp = g.session_fp || '';
      // 列表接口只返回会话摘要；点击「查看明细」弹出明细窗时才按需拉取该会话明细。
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
          ? '<button class="btn ghost" type="button" data-sess-open="' + count + '" data-sess-fp="' + T(fp) + '">查看明细</button>'
          : '<span class="muted">—</span>'}</td>
      </tr>`;
    }).join('');

    async function openSession(btn) {
      if (!loadDetail) return;
      const fp = btn.dataset.sessFp || '';
      let items;
      try {
        items = (await loadDetail(fp)).slice().reverse();
      } catch (e) {
        App.flash('明细加载失败：' + ((e && e.message) || e), true);
        return;
      }
      const close = App.modal(`
        <div class="modal modal-wide">
          <button class="modal-close" data-close>×</button>
          <h3>会话明细 · ${App.esc(sessLabel(fp))}</h3>
          <p class="modal-sub">共 ${fmt(items.length)} 次调用，按时间正序排列</p>
          <div style="max-height:60vh;overflow:auto;">
            <table style="margin:0;">
              <tr><th>接收时间</th><th>源</th><th>模型</th><th>流</th><th>状态</th><th>码</th><th>耗时</th><th>Token</th><th>错误</th><th>操作</th></tr>
              ${items.map(i => callRow(i, T, tokCell)).join('')}
            </table>
          </div>
        </div>`);
      close.root.querySelectorAll('.log-view-btn').forEach(btn => btn.addEventListener('click', () => {
        if (window.LogsRender && window.LogsRender.openPayload) {
          window.LogsRender.openPayload(+btn.dataset.logId, btn);
        }
      }));
    }
    tbody.querySelectorAll('[data-sess-open]').forEach(btn => btn.addEventListener('click', () => openSession(btn)));
    bindSessionLinks(tbody);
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

  window.LogsRender = { ...prev, renderSessions };
}
