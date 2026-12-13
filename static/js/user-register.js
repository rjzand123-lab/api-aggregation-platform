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
    status = await Api.call('/api/user?route=register_status', {}, true);
  } catch (e) { /* 查询失败不阻塞，交由提交时后端裁决 */ }
  if (status && !status.enabled) {
    closedBox.style.display = '';
    closedBox.innerHTML = '<div class="alert err">注册已关闭，请联系管理员开通账号</div>';
    form.style.display = 'none';
    return;
  }

  // 邀请链接进来时给一句确认：让用户知道「我是被谁邀请的、能拿到什么」。
  // 邀请码无效也不提示错误——后端会静默按自然注册处理。
  const inviteFromUrl = new URLSearchParams(location.search).get('invite') || '';
  if (inviteFromUrl) {
    const hint = document.getElementById('invite-hint');
    if (hint) {
      hint.style.display = '';
      hint.innerHTML = '<div class="alert">你正在通过好友邀请链接注册，注册后自动生效。</div>';
    }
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
    // 协议同意：未勾选不允许提交。
    //
    // 放在最后检查而不是最前：用户填完账号密码才看到「请先同意协议」，
    // 会觉得自己白填了；反过来先检查协议、后指出密码问题，同样别扭。
    // 依次指出第一个问题更符合填表直觉。
    const agree = document.getElementById('reg-agree');
    if (agree && !agree.checked) {
      errBox.innerHTML = '<div class="alert err">请先阅读并同意《用户协议》和《隐私协议》</div>';
      return;
    }

    btn.disabled = true; btn.textContent = '注册中…';
    try {
      await Api.call('/api/user?route=register', {
        method: 'POST',
        // 邀请来源：注册页没有邀请码输入框，只认邀请链接里的 ?invite=
        body: { username, password, password2, invite: new URLSearchParams(location.search).get('invite') || '' },
        csrf: true,
      }, true);
      window.location.href = '/user/login.html?registered=1';
    } catch (err) {
      errBox.innerHTML = '<div class="alert err">' + App.esc(err.message) + '</div>';
      btn.disabled = false; btn.textContent = '注册';
    }
  });
})();