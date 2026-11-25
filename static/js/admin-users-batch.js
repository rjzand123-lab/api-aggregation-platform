/* ============================================================
   管理后台 · 用户 / 批量选择与批量操作
   本文件从 admin-users.js 拆出（原文件超 200 行硬上限）。
   职责：全选/单选联动、批量封禁/批量删除的确认与提交。
   用法：admin-users.js 每次渲染完列表后调 bind({ state, reload, apiErr })。
   依赖：App.confirmDialog / App.flash、Api.call、admin-users-render.js
   ============================================================ */
'use strict';

window.AdminUsersBatch = (() => {

  /**
   * 绑定批量区。
   *
   * 用事件委托绑在 tbody 上（行会被整体重绘，逐行绑会失效）。
   * 确认文案带上用户名（最多列 5 个）而不是只报数量：删除不可恢复，
   * 管理员必须能在确认框里核对自己选的是谁。
   *
   * @param {{state:{users:Array}, reload:Function, apiErr:Function}} ctx
   */
  function bind(ctx) {
    const { state, reload, apiErr } = ctx;
    const users = () => state.users;
    const tbody = document.getElementById('user-rows');
    const banBtn = document.getElementById('user-batch-ban');
    const delBtn = document.getElementById('user-batch-del');
    const checkAll = document.getElementById('user-check-all');

    const selected = () =>
      Array.from(document.querySelectorAll('.user-check:checked')).map(c => +c.dataset.id);

    const sync = () => {
      const n = selected().length;
      const el = document.getElementById('user-sel-count');
      if (el) {
        if (n) el.innerHTML = '已选 <b>' + n + '</b> 个用户';
        else el.innerHTML = AdminUsersRender.statsHtml(users());
      }
      if (banBtn) banBtn.disabled = n === 0;
      if (delBtn) delBtn.disabled = n === 0;
      if (checkAll) {
        const all = document.querySelectorAll('.user-check').length;
        checkAll.checked = all > 0 && n === all;
      }
    };

    if (checkAll) {
      checkAll.addEventListener('change', () => {
        document.querySelectorAll('.user-check').forEach(c => { c.checked = checkAll.checked; });
        sync();
      });
    }
    tbody.addEventListener('change', e => {
      if (e.target.classList && e.target.classList.contains('user-check')) sync();
    });

    const run = (action, label) => {
      const ids = selected();
      if (!ids.length) return;
      const names = ids.slice(0, 5)
        .map(id => (users().find(u => +u.id === id) || {}).username || ('#' + id))
        .join('、');
      const more = ids.length > 5 ? ' 等 ' + ids.length + ' 个' : '';
      const tip = action === 'delete'
        ? '确认删除 ' + names + more + '？该操作不可恢复，其全部密钥与接入源会一并删除。'
        : '确认' + label + ' ' + names + more + '？' + (action === 'ban' ? '封禁后其密钥立即失效。' : '');
      App.confirmDialog(tip, () => {
        Api.call('/api/admin.php?route=user_batch', {
          method: 'POST', body: { action, ids }, csrf: true,
        }).then(r => {
          App.flash(label + '成功（' + (r.affected || ids.length) + ' 项）');
          reload();
        }).catch(apiErr);
      });
    };

    if (banBtn) banBtn.addEventListener('click', () => run('ban', '封禁'));
    if (delBtn) delBtn.addEventListener('click', () => run('delete', '删除'));
    sync();
  }

  return { bind };
})();
