/* ============================================================
   管理后台 · 系统设置 /「修改我的密码」卡片（admin-settings-account.js）

   职责：管理员自助修改自己的登录密码。
   后端：POST /api/admin.php?route=admin_pass_change
         body { old_password, new_password } → { revoked_sessions }

   为什么单独一张卡：旧版全仓没有管理员改密入口，初始密码只能一直用。
   该路由非 ro（POST + CSRF），改密成功后后端会把该管理员的其它会话踢掉。
   本次改动只做「能点、能看状态」，视觉细节交给 UI 专项。
   ============================================================ */
'use strict';

const AdminSettingsAccount = (() => {

  /** 生成卡片 HTML（常驻 DOM，由 admin-settings-layout 在弹窗打开时搬入） */
  function card() {
    return `<div class="card">
      <h3>修改我的密码</h3>
      <p class="modal-sub">
        修改当前登录管理员的密码。需要先验证<strong>当前密码</strong>；
        新密码 8-72 位且须同时含字母与数字。改密成功后，你在其它设备/浏览器
        上的旧登录会立即失效（当前这次操作不受影响）。
      </p>
      <div class="ff" style="margin-bottom:10px;">
        <input type="password" id="pwd-old" autocomplete="current-password" placeholder=" ">
        <label>当前密码</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="password" id="pwd-new" autocomplete="new-password" placeholder=" ">
        <label>新密码（8-72 位，含字母与数字）</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="password" id="pwd-new2" autocomplete="new-password" placeholder=" ">
        <label>确认新密码</label>
      </div>
      <button class="btn primary" id="pwd-save">保存新密码</button>
    </div>`;
  }

  /**
   * 提交改密请求。
   * @returns {Promise<void>}
   */
  async function submit(view) {
    const oldEl = view.querySelector('#pwd-old');
    const newEl = view.querySelector('#pwd-new');
    const new2El = view.querySelector('#pwd-new2');
    if (!oldEl || !newEl || !new2El) return;

    const oldPass = oldEl.value;
    const newPass = newEl.value;
    if (!oldPass || !newPass) { App.flash('请填写当前密码与新密码', true); return; }
    if (newPass !== new2El.value) { App.flash('两次输入的新密码不一致', true); return; }
    if (newPass.length < 8 || !/[A-Za-z]/.test(newPass) || !/[0-9]/.test(newPass)) {
      App.flash('新密码须 8 位以上且同时包含字母与数字', true);
      return;
    }

    try {
      const res = await Api.call('/api/admin.php?route=admin_pass_change', {
        method: 'POST',
        body: { old_password: oldPass, new_password: newPass },
        csrf: true,
      });
      // 立刻清空输入框，避免密码以明文停留在 DOM 里。
      oldEl.value = ''; newEl.value = ''; new2El.value = '';
      const n = (res && typeof res.revoked_sessions === 'number') ? res.revoked_sessions : 0;
      App.flash(n > 0
        ? ('密码已更新，其它 ' + n + ' 个会话已失效')
        : '密码已更新');
    } catch (e) {
      App.flash(e.message || '修改失败', true);
    }
  }

  /** 绑定保存事件 */
  function mount(view) {
    const btn = view.querySelector('#pwd-save');
    if (!btn) return;
    btn.addEventListener('click', () => submit(view));
  }

  return { card, mount };
})();
