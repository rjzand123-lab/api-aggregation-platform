/* ============================================================
   管理后台 · 用户 / 新建用户弹窗
   本文件从 admin-users.js 拆出（原文件超 200 行硬上限）。
   职责：只负责「新建用户」弹窗的表单与提交。
   用法：admin-users.js 绑定 #user-add 后调 open({ reload, apiErr })。
   依赖：App.modal / App.flash、Api.call、KeyTiers.LEVELS
   ============================================================ */
'use strict';

window.AdminUsersCreate = (() => {
  const T = App.esc;

  /**
   * 新建用户弹窗：等级默认初级（0），文案取自 KeyTiers.LEVELS，不硬编码
   * @param {{reload:Function, apiErr:Function}} ctx
   */
  function open(ctx) {
    const { reload, apiErr } = ctx;
    const close = App.modal(`
      <div class="modal" style="max-width:420px;">
        <button class="modal-close" data-close>×</button>
        <h3>新建用户</h3>
        <form id="user-form">
          <div class="ff">
            <input type="text" name="username" placeholder=" " required>
            <label>用户名</label>
          </div>
          <p class="ff-hint">3-50 位，仅限字母、数字、下划线</p>
          <div class="ff">
            <input type="password" name="password" placeholder=" " required>
            <label>密码</label>
          </div>
          <p class="ff-hint">8-72 位，须同时包含字母和数字</p>
          <div class="ff">
            <select name="level" title="等级决定该用户可勾选的密钥档位">
              ${KeyTiers.LEVELS.map((name, i) => `<option value="${i}">${T(name)}</option>`).join('')}
            </select>
            <label>等级</label>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">创建</button>
          </div>
        </form>
      </div>`);
    document.getElementById('user-form').addEventListener('submit', async e => {
      e.preventDefault();
      const f = e.target;
      try {
        await Api.call('/api/admin.php?route=user_create', {
          method: 'POST',
          body: { username: f.username.value.trim(), password: f.password.value, level: +f.level.value },
          csrf: true,
        });
        close(); App.flash('已创建'); reload();
      } catch (err) { apiErr(err); }
    });
  }

  return { open };
})();
