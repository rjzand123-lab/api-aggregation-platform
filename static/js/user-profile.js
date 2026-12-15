/* ============================================================
   个人中心页（user/profile.html）
   三块：改昵称 / 绑定邮箱（预留验证）/ 修改密码
   ============================================================ */
'use strict';

(async () => {
  const view = document.getElementById('app-view');
  const T = App.esc;

  let me;
  try { me = await UserCommon.getMe(); } catch (e) {
    view.innerHTML = '<div class="alert err">' + T(e.message) + '</div>';
    return;
  }
  UserCommon.bindLogout();
  const topUser = document.getElementById('top-user');
  if (topUser) topUser.textContent = me.nickname || me.username;

  view.innerHTML = `
    <div class="grid-2 account-grid">
      <div class="card">
        <h2>昵称</h2>
        <form id="nick-form" class="account-form">
          <div class="ff">
            <input type="text" name="nickname" placeholder=" " maxlength="30" value="${T(me.nickname || '')}" autocomplete="nickname">
            <label>显示昵称</label>
          </div>
          <p class="ff-hint">最多 30 个字，留空则显示用户名（${T(me.username)}）。</p>
          <div id="nick-msg"></div>
          <button class="btn primary" type="submit">保存昵称</button>
        </form>
      </div>

      <div class="card">
        <h2>绑定邮箱</h2>
        <form id="email-form" class="account-form">
          <div class="ff">
            <input type="email" name="email" placeholder=" " maxlength="254" value="${T(me.email || '')}" autocomplete="email">
            <label>邮箱</label>
          </div>
          <p class="ff-hint">当前只保存邮箱地址，暂不发送验证邮件；后续接入登录系统后再开放验证。${me.email && !me.email_verified ? '（当前邮箱未验证）' : ''}</p>
          <div id="email-msg"></div>
          <button class="btn primary" type="submit">保存邮箱</button>
        </form>
      </div>
    </div>

    <div class="card">
      <h2>修改密码</h2>
      <form id="pass-form" class="account-form">
        <div class="ff">
          <input type="password" name="old_password" placeholder=" " autocomplete="current-password" required>
          <label>当前密码</label>
        </div>
        <div class="ff-row">
          <div class="ff">
            <input type="password" name="new_password" placeholder=" " autocomplete="new-password" required>
            <label>新密码</label>
          </div>
          <div class="ff">
            <input type="password" name="new_password2" placeholder=" " autocomplete="new-password" required>
            <label>确认新密码</label>
          </div>
        </div>
        <p class="ff-hint">8-72 位，须同时包含字母和数字。修改后其他设备需要重新登录。</p>
        <div id="pass-msg"></div>
        <button class="btn primary" type="submit">修改密码</button>
      </form>
    </div>

    <div id="login-logs-slot"></div>`;

  if (typeof UserLoginLogs !== 'undefined') UserLoginLogs.mount(document.getElementById('login-logs-slot'));

  const show = (id, ok, text) => {
    const box = document.getElementById(id);
    box.innerHTML = '<div class="alert ' + (ok ? 'ok' : 'err') + '">' + T(text) + '</div>';
  };
  const busy = (btn, on, label) => {
    btn.disabled = on;
    btn.textContent = on ? '处理中…' : label;
  };

  // 昵称
  const nickForm = document.getElementById('nick-form');
  nickForm.addEventListener('submit', async e => {
    e.preventDefault();
    const btn = nickForm.querySelector('button');
    const nickname = nickForm.nickname.value.trim();
    if ([...nickname].length > 30) { show('nick-msg', false, '昵称最多 30 个字'); return; }
    busy(btn, true);
    try {
      const d = await Api.call('/api/user?route=profile_update', { method: 'POST', body: { nickname }, csrf: true }, true);
      me.nickname = d.nickname;
      if (topUser) topUser.textContent = d.nickname || me.username;
      show('nick-msg', true, '昵称已保存');
    } catch (err) { show('nick-msg', false, err.message); }
    finally { busy(btn, false, '保存昵称'); }
  });

  // 邮箱
  const emailForm = document.getElementById('email-form');
  emailForm.addEventListener('submit', async e => {
    e.preventDefault();
    const btn = emailForm.querySelector('button');
    const email = emailForm.email.value.trim();
    if (!email) { show('email-msg', false, '请填写邮箱'); return; }
    busy(btn, true);
    try {
      const d = await Api.call('/api/user?route=email_bind', { method: 'POST', body: { email }, csrf: true }, true);
      me.email = d.email; me.email_verified = false;
      show('email-msg', true, '邮箱已保存（未验证）');
    } catch (err) { show('email-msg', false, err.message); }
    finally { busy(btn, false, '保存邮箱'); }
  });

  // 密码
  const passForm = document.getElementById('pass-form');
  passForm.addEventListener('submit', async e => {
    e.preventDefault();
    const btn = passForm.querySelector('button');
    const oldPass = passForm.old_password.value;
    const newPass = passForm.new_password.value;
    const newPass2 = passForm.new_password2.value;
    if (newPass.length < 8 || newPass.length > 72 || !/[A-Za-z]/.test(newPass) || !/[0-9]/.test(newPass)) {
      show('pass-msg', false, '密码须为 8-72 位，且同时包含字母和数字'); return;
    }
    if (newPass !== newPass2) { show('pass-msg', false, '两次输入的新密码不一致'); return; }
    busy(btn, true);
    try {
      const d = await Api.call('/api/user?route=password_change', {
        method: 'POST', body: { old_password: oldPass, new_password: newPass }, csrf: true,
      }, true);
      passForm.reset();
      const n = +d.revoked_sessions || 0;
      show('pass-msg', true, '密码已修改' + (n > 0 ? '，其他 ' + n + ' 个设备已退出登录' : ''));
    } catch (err) { show('pass-msg', false, err.message); }
    finally { busy(btn, false, '修改密码'); }
  });
})();
