/* ============================================================
   用户端 · 工单（user/tickets.html）
   职责：列出自己的工单、新建申诉、查看详情并回复。
   依赖：common.js、common-modal.js、api.js、user-common.js
   后端：/api/user.php?route=tickets|ticket_create|ticket_get|ticket_reply
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) { return; }
  UserCommon.bindLogout();
  document.getElementById('top-user').textContent = me.username;

  const view = document.getElementById('app-view');
  const T = App.esc;
  let tickets = [];

  const STATUS = {
    open: ['待处理', 'warn'],
    processing: ['处理中', 'mid'],
    closed: ['已关闭', 'off'],
  };
  const statusBadge = s => {
    const it = STATUS[s] || [s || '—', 'off'];
    return '<span class="badge ' + it[1] + ' sm">' + T(it[0]) + '</span>';
  };

  function render() {
    const rows = tickets.length ? tickets.map(t =>
      '<tr><td>#' + (+t.id) + '</td><td>' + T(t.subject) + '</td><td>' + statusBadge(t.status) + '</td>'
      + '<td class="mono">' + T(t.updated_at || t.created_at || '') + '</td>'
      + '<td><button class="btn sm ghost" data-open="' + (+t.id) + '">查看 / 回复</button></td></tr>'
    ).join('') : '<tr><td colspan="5" class="empty">还没有工单。被暂停 API 权限时可在这里提交申诉。</td></tr>';

    view.innerHTML = `
      <div class="view-head" style="margin-bottom:12px;">
        <h2>工单</h2>
        <div style="display:flex;gap:8px;align-items:center;">
          <span class="muted">共 ${tickets.length} 条</span>
          <button class="btn primary" id="ticket-new">＋ 提交工单</button>
        </div>
      </div>
      <p class="muted" style="font-size:var(--fs-1,11px);line-height:1.7;margin-bottom:12px;">
        账号被暂停 API 权限、或对计费/使用有疑问时，在这里提交。管理员会从工单直接查看对应的原始请求。
      </p>
      <div class="card"><table>
        <tr><th>编号</th><th>主题</th><th>状态</th><th>更新时间</th><th>操作</th></tr>
        ${rows}
      </table></div>`;

    document.getElementById('ticket-new').addEventListener('click', openCreate);
    view.querySelectorAll('[data-open]').forEach(b =>
      b.addEventListener('click', () => openDetail(+b.dataset.open)));
  }

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    try {
      const d = await Api.call('/api/user.php?route=tickets', {}, true);
      tickets = d.tickets || [];
      render();
    } catch (e) {
      view.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>';
    }
  }

  function openCreate() {
    App.modal(`
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>提交工单</h3>
        <p class="modal-sub">请写清楚账号、时间和遇到的问题。API 被暂停的申诉会自动关联到那条违规请求。</p>
        <div class="ff"><input type="text" id="tk-subject" maxlength="200" placeholder=" "><label>主题</label></div>
        <div class="ff"><textarea id="tk-content" maxlength="4000" rows="6" placeholder=" "></textarea><label>详细说明</label></div>
        <div class="modal-actions">
          <button class="btn ghost" data-close>取消</button>
          <button class="btn primary" id="tk-send">提交</button>
        </div>
      </div>`);
    document.getElementById('tk-send').addEventListener('click', async () => {
      const subject = document.getElementById('tk-subject').value.trim();
      const content = document.getElementById('tk-content').value.trim();
      if (!subject || !content) { App.flash('主题和说明都要填', true); return; }
      try {
        await Api.call('/api/user.php?route=ticket_create', {
          method: 'POST', csrf: true,
          body: { subject, content, category: 'appeal' },
        });
        App.flash('已提交');
        document.querySelector('.modal-close')?.click();
        load();
      } catch (e) { App.flash(e.message, true); }
    });
  }

  async function openDetail(id) {
    let d;
    try { d = await Api.call('/api/user.php?route=ticket_get&id=' + id, {}, true); }
    catch (e) { App.flash(e.message, true); return; }
    const t = d.ticket || {};
    const msgs = d.messages || [];
    const body = msgs.map(m => `
      <div style="border:1px solid var(--line,#333);border-radius:8px;padding:9px 11px;margin:8px 0;${m.is_admin ? 'background:rgba(64,200,120,.06);' : ''}">
        <div style="display:flex;justify-content:space-between;font-size:var(--fs-1,11px);opacity:.75;">
          <b>${T(m.is_admin ? '管理员' : (m.author_name || '我'))}</b><span>${T(m.created_at || '')}</span>
        </div>
        <div style="white-space:pre-wrap;word-break:break-word;margin-top:6px;line-height:1.7;">${T(m.content)}</div>
      </div>`).join('');
    const canReply = t.status !== 'closed';
    App.modal(`
      <div class="modal" style="max-width:680px;">
        <button class="modal-close" data-close>×</button>
        <h3>#${(+t.id)} ${T(t.subject)}</h3>
        <p class="modal-sub">${statusBadge(t.status)} 提交于 ${T(t.created_at || '')} · 最近更新 ${T(t.updated_at || '')}</p>
        <div style="max-height:46vh;overflow:auto;">${body || '<div class="empty">暂无消息</div>'}</div>
        ${canReply ? '<div class="ff"><textarea id="tr-content" rows="4" maxlength="4000" placeholder=" "></textarea><label>补充说明 / 回复</label></div>'
          + '<div class="modal-actions"><button class="btn primary" id="tr-send">发送</button></div>'
          : '<p class="hint">工单已关闭。如仍有问题，请新建一张工单。</p>'}
      </div>`);
    const send = document.getElementById('tr-send');
    if (send) send.addEventListener('click', async () => {
      const content = document.getElementById('tr-content').value.trim();
      if (!content) { App.flash('请先填写内容', true); return; }
      try {
        await Api.call('/api/user.php?route=ticket_reply', {
          method: 'POST', csrf: true, body: { id: +t.id, content },
        });
        App.flash('已发送');
        document.querySelector('.modal-close')?.click();
        load();
      } catch (e) { App.flash(e.message, true); }
    });
  }

  load();
})();
