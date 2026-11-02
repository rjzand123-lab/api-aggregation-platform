/* ============================================================
   用户注册页（user/register.html）
   开关关闭时页面直接提示不渲染表单（服务端才是最终裁决）；
   提交前本地校验 + CSRF，成功后跳转登录页。
   ============================================================ */
'use strict';

(async () => {
  const errBox = document.getElementById('err-box');
  const closedBox = document.getElementById('closed-box');
  const form = document.getElementById('reg-form');

  // 查询注册开关：关闭则隐藏表单（后端 403 仍是硬保障，此处只为体验）
  let status = null;
  try {
    status = await Api.call('/api/user.php?route=register_status', {}, true);
  } catch (e) { /* 查询失败不阻塞，交由提交时后端裁决 */ }
  if (status && !status.enabled) {
    closedBox.style.display = '';
    closedBox.innerHTML = '<div class="alert err">注册已关闭，请联系管理员开通账号</div>';
    form.style.display = 'none';
    return;
  }

  form.addEventListener('submit', async function (e) {
    e.preventDefault();
    errBox.innerHTML = '';
    const btn = this.querySelector('button');

    const username = this.username.value.trim();
    const password = this.password.value;
    const password2 = this.password2.value;

    if (!/^[A-Za-z0-9_\-\u4e00-\u9fa5]{3,50}$/.test(username)) {
      errBox.innerHTML = '<div class="alert err">用户名须为 3-50 位，仅限字母、数字、下划线、短横线和中文</div>';
      return;
    }
    if (password.length < 8 || password.length > 72 || !/[A-Za-z]/.test(password) || !/[0-9]/.test(password)) {
      errBox.innerHTML = '<div class="alert err">密码须为 8-72 位，且同时包含字母和数字</div>';
      return;
    }
    if (password !== password2) {
      errBox.innerHTML = '<div class="alert err">两次输入的密码不一致</div>';
      return;
    }

    btn.disabled = true; btn.textContent = '注册中…';
    try {
      await Api.call('/api/user.php?route=register', {
        method: 'POST',
        body: { username, password },
        csrf: true,
      }, true);
      window.location.href = '/user/login.html?registered=1';
    } catch (err) {
      errBox.innerHTML = '<div class="alert err">' + App.esc(err.message) + '</div>';
      btn.disabled = false; btn.textContent = '注册';
    }
  });
})();