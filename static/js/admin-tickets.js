/* ============================================================
   管理端 · 工单（yqapi/tickets.html）
   职责：列表 / 详情 / 回复 / 关闭 / 解除 API 暂停；
         「查看对应请求」复用内容安全页的请求体弹窗。
   后端：/api/admin.php?route=tickets|ticket_get|ticket_reply|ticket_close|ticket_unban|ticket_complete
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  let status = '';
  const STATUS = { open: ['待处理', 'warn'], processing: ['处理中', 'mid'], closed: ['已关闭', 'off'] };
  const badge = s => { const it = STATUS[s] || [s || '—', 'off']; return '<span class="badge ' + it[1] + ' sm">' + T(it[0]) + '</span>'; };

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=tickets' + (status ? '&status=' + encodeURIComponent(status) : ''), {}, true); }
    catch (e) { view.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>'; return; }
    const list = d.tickets || [];
    const c = d.counts || {};
    const tabs = [['', '全部'], ['open', '待处理'], ['processing', '处理中'], ['closed', '已关闭']].map(([v, label]) =>
      '<button type="button" class="src-tab' + (status === v ? ' is-on' : '') + '" data-st="' + v + '">'
      + label + '<span class="src-tab-n">' + (v ? (c[v] || 0) : (c.open || 0) + (c.processing || 0) + (c.closed || 0)) + '</span></button>').join('');
    const rows = list.length ? list.map(t =>
      '<tr><td>#' + (+t.id) + '</td><td>' + T(t.username || ('#' + (t.user_id || 0))) + '</td>'
      + '<td>' + T(t.subject) + '</td><td>' + badge(t.status) + '</td>'
      + '<td class="mono">' + T(t.updated_at || t.created_at || '') + '</td>'
      + '<td><button class="btn sm ghost" data-open="' + (+t.id) + '">查看</button></td></tr>'
    ).join('') : '<tr><td colspan="6" class="empty">没有工单</td></tr>';

    view.innerHTML = `
      <div class="view-head"><h2>工单</h2>
        <p class="hint" style="margin:4px 0 0;">用户申诉入口。打开工单可直接查看对应的违规请求，核实后可解除 API 暂停。</p>
      </div>
      <div class="card">
        <div class="src-tabs" role="tablist">${tabs}</div>
        <table><tr><th>编号</th><th>用户</th><th>主题</th><th>状态</th><th>更新时间</th><th>操作</th></tr>${rows}</table>
      </div>`;
    view.querySelectorAll('[data-st]').forEach(b => b.addEventListener('click', () => { status = b.dataset.st; load(); }));
    view.querySelectorAll('[data-open]').forEach(b => b.addEventListener('click', () => open(+b.dataset.open)));
  }

  async function open(id) {
    let d;
    try { d = await Api.call('/api/admin.php?route=ticket_get&id=' + id, {}, true); }
    catch (e) { AdminCommon.apiErr(e); return; }
    const t = d.ticket || {};
    const msgs = d.messages || [];
    const body = msgs.map(m => `
      <div style="border:1px solid var(--line,#333);border-radius:8px;padding:9px 11px;margin:8px 0;${m.is_admin ? 'background:rgba(64,200,120,.06);' : ''}">
        <div style="display:flex;justify-content:space-between;font-size:var(--fs-1,11px);opacity:.75;">
          <b>${T(m.is_admin ? ('管理员 ' + (m.author_name || '')) : (m.author_name || '用户'))}</b><span>${T(m.created_at || '')}</span>
        </div>
        <div style="white-space:pre-wrap;word-break:break-word;margin-top:6px;line-height:1.7;">${T(m.content)}</div>
      </div>`).join('');
    const ban = d.ban;
    const ref = t.moderation_ref || (ban && ban.moderation_ref) || '';
    const canReply = t.status !== 'closed';

    App.modal(`
      <div class="modal" style="max-width:760px;">
        <button class="modal-close" data-close>×</button>
        <h3>#${(+t.id)} ${T(t.subject)}</h3>
        <p class="modal-sub">${T(t.username || '')} · ${badge(t.status)} · 提交于 ${T(t.created_at || '')}</p>
        ${ban ? '<p class="modal-sub" style="color:#e0a33a;">该用户 API 权限暂停中：' + T(ban.reason || '') + '</p>' : ''}
        <div style="max-height:42vh;overflow:auto;">${body || '<div class="empty">暂无消息</div>'}</div>
        ${canReply ? '<div class="ff"><textarea id="at-content" rows="4" maxlength="4000" placeholder=" "></textarea><label>回复用户</label></div>' : ''}
        <div class="modal-actions" style="justify-content:flex-start;flex-wrap:wrap;">
          ${canReply ? '<button class="btn primary" id="at-send">发送回复</button>' : ''}
          ${ref ? '<button class="btn ghost" id="at-view">查看对应请求</button>' : ''}
          ${ban ? '<button class="btn ghost" id="at-unban">解除 API 暂停</button>' : ''}
          ${(t.status !== 'closed' || ban) ? '<button class="btn primary" id="at-done">处理完成</button>' : ''}
          ${t.status !== 'closed' ? '<button class="btn danger" id="at-close">关闭工单</button>' : ''}
        </div>
      </div>`);

    const closeModal = () => document.querySelector('.modal-close')?.click();
    const call = (route, extra) => Api.call('/api/admin.php?route=' + route, {
      method: 'POST', csrf: true, body: Object.assign({ id: +t.id }, extra || {}),
    });

    const viewBtn = document.getElementById('at-view');
    if (viewBtn) viewBtn.addEventListener('click', () => {
      if (typeof AdminModerationRecordModal === 'undefined') { App.flash('查看组件未加载，请刷新页面', true); return; }
      AdminModerationRecordModal.open(ref, { username: t.username, blocked: true, labels: [], score: 0 });
    });

    const send = document.getElementById('at-send');
    if (send) send.addEventListener('click', async () => {
      const content = document.getElementById('at-content').value.trim();
      if (!content) { App.flash('请先填写回复', true); return; }
      try { await call('ticket_reply', { content }); App.flash('已回复'); closeModal(); load(); }
      catch (e) { AdminCommon.apiErr(e); }
    });

    const unban = document.getElementById('at-unban');
    if (unban) unban.addEventListener('click', async () => {
      try { await call('ticket_unban'); App.flash('已解除 API 暂停'); closeModal(); load(); }
      catch (e) { AdminCommon.apiErr(e); }
    });

    // 处理完成：解除暂停（若还在暂停）+ 关单，一步到位。
    // 只点「关闭工单」不会解除暂停，实测会留下「工单关了、账号还停着」的状态。
    const doneBtn = document.getElementById('at-done');
    if (doneBtn) doneBtn.addEventListener('click', async () => {
      try { await call('ticket_complete'); App.flash('已处理完成'); closeModal(); load(); }
      catch (e) { AdminCommon.apiErr(e); }
    });

    const closeBtn = document.getElementById('at-close');
    if (closeBtn) closeBtn.addEventListener('click', async () => {
      try { await call('ticket_close'); App.flash('已关闭'); closeModal(); load(); }
      catch (e) { AdminCommon.apiErr(e); }
    });
  }

  load();
})();
