/* ============================================================
   管理端 · 签到惩罚（yqapi/checkin-penalty.html）
   职责：列出签到失败惩罚事件（证据留痕），支持手动解除；
   后端：/api/admin?route=checkin_penalties|checkin_penalty_lift
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const KIND = { fail: ['伪造失败', 'bad'], lift: ['管理员解除', 'ok'], success: ['签到成功清零', 'mid'] };

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin?route=checkin_penalties', {}, true); }
    catch (e) { view.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>'; return; }
    const list = d.list || [];
    const rows = list.length ? list.map(e => {
      const k = KIND[e.kind] || [e.kind || '—', 'off'];
      const until = e.permanent ? '永久' : (e.block_until || '—');
      const canLift = e.kind === 'fail' && (e.permanent || e.block_until);
      return '<tr><td>' + (+e.id) + '</td><td>' + T(e.username || ('#' + (e.user_id || 0))) + '</td>'
        + '<td><span class="badge ' + k[1] + ' sm">' + T(k[0]) + '</span></td>'
        + '<td>' + T(e.reason || '—') + '</td><td>' + (+e.fail_count) + '</td>'
        + '<td>' + T(until) + '</td><td>' + T(e.ip || '') + '</td>'
        + '<td class="mono">' + T(e.created_at || '') + '</td>'
        + '<td>' + (canLift ? '<button class="btn sm danger" data-lift="' + (+e.user_id) + '">解除</button>' : '') + '</td></tr>';
    }).join('') : '<tr><td colspan="9" class="empty">没有记录</td></tr>';

    view.innerHTML = `
      <div class="view-head"><h2>签到惩罚</h2>
        <p class="hint" style="margin:4px 0 0;">签到请求被判定为伪造时按 1/2/4/8… 天翻倍限制，超过 100 年按永久；每次失败都留有证据，可手动解除。</p>
      </div>
      <div class="card">
        <table><tr><th>编号</th><th>用户</th><th>类型</th><th>原因</th><th>累计失败</th><th>限制至</th><th>IP</th><th>时间</th><th>操作</th></tr>${rows}</table>
      </div>`;
    view.querySelectorAll('[data-lift]').forEach(b => b.addEventListener('click', async () => {
      if (!confirm('确认解除该用户的签到限制？')) return;
      try {
        await Api.call('/api/admin?route=checkin_penalty_lift', { method: 'POST', csrf: true, body: { user_id: +b.dataset.lift } });
        App.flash('已解除签到限制');
        load();
      } catch (err) { AdminCommon.apiErr(err); }
    }));
  }

  load();
})();
