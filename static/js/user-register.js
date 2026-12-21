/* ============================================================
   用户注册页（user/register.html）
   注册流程：填写邮箱/用户名/密码 → 获取邮箱验证码 → 提交注册。
   远端认证模式由服务端决定是否走平台；前端只调本站接口。
   ============================================================ */
'use strict';

(async () => {
  const errBox = document.getElementById('err-box');
  const closedBox = document.getElementById('closed-box');
  const form = document.getElementById('reg-form');
  const sendBtn = document.getElementById('send-code');
  const codeInput = form.code;
  const inviteFromUrl = new URLSearchParams(location.search).get('invite') || '';
  let countdown = 0;
  let timer = null;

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
  if (inviteFromUrl) {
    const hint = document.getElementById('invite-hint');
    if (hint) {
      hint.style.display = '';
      hint.innerHTML = '<div class="alert">你正在通过好友邀请链接注册，注册后自动生效。</div>';
    }
  }

  function showErr(msg) {
    errBox.innerHTML = '<div class="alert err">' + App.esc(msg) + '</div>';
  }
  function showOK(msg) {
    errBox.innerHTML = '<div class="alert ok">' + App.esc(msg) + '</div>';
  }
  function setBusy(btn, busy, text) {
    btn.disabled = busy;
    btn.textContent = text;
  }

  // 本地校验：与后端 registerUsernameInvalidMsg / RegisterValidatePassword 同一口径。
  // 返回第一个问题；空串表示通过。
  function validate(needCode) {
    const username = form.username.value.trim();
    const email = form.email.value.trim();
    const password = form.password.value;
    const password2 = form.password2.value;
    if (!/^[A-Za-z0-9_\-\u4e00-\u9fa5]{3,50}$/.test(username)) {
      return '用户名须为 3-50 位，仅限字母、数字、下划线、短横线和中文';
    }
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
      return '邮箱格式不正确';
    }
    if (password.length < 8 || password.length > 72 || !/[A-Za-z]/.test(password) || !/[0-9]/.test(password)) {
      return '密码须为 8-72 位，且同时包含字母和数字';
    }
    if (password !== password2) {
      return '两次输入的密码不一致';
    }
    if (needCode && !form.code.value.trim()) {
      return '请填写邮箱验证码';
    }
    return '';
  }

  function startCountdown() {
    countdown = 60;
    sendBtn.disabled = true;
    sendBtn.textContent = countdown + ' 秒后重发';
    if (timer) clearInterval(timer);
    timer = setInterval(() => {
      countdown -= 1;
      if (countdown <= 0) {
        clearInterval(timer);
        timer = null;
        sendBtn.disabled = false;
        sendBtn.textContent = '重新发送';
        return;
      }
      sendBtn.textContent = countdown + ' 秒后重发';
    }, 1000);
  }

  sendBtn.addEventListener('click', async function () {
    if (countdown > 0) return;
    errBox.innerHTML = '';
    const msg = validate(false);
    if (msg) { showErr(msg); return; }
    setBusy(sendBtn, true, '发送中…');
    try {
      await Api.call('/api/user?route=register_send', {
        method: 'POST',
        body: {
          username: form.username.value.trim(),
          email: form.email.value.trim(),
          password: form.password.value,
          password2: form.password2.value,
          invite: inviteFromUrl,
        },
      }, true);
      showOK('验证码已发送至您的邮箱，请在 5 分钟内完成注册');
      startCountdown();
      codeInput.focus();
    } catch (err) {
      showErr(err.message);
      setBusy(sendBtn, false, '获取验证码');
    }
  });

  form.addEventListener('submit', async function (e) {
    e.preventDefault();
    errBox.innerHTML = '';
    const btn = this.querySelector('button[type="submit"]');
    const msg = validate(true);
    if (msg) { showErr(msg); return; }
    // 协议同意放在最后检查：用户填完账号密码才看到提示，会觉得自己白填了。
    const agree = document.getElementById('reg-agree');
    if (agree && !agree.checked) {
      showErr('请先阅读并同意《用户协议》和《隐私协议》');
      return;
    }
    btn.disabled = true; btn.textContent = '注册中…';
    try {
      await Api.call('/api/user?route=register', {
        method: 'POST',
        body: {
          username: form.username.value.trim(),
          email: form.email.value.trim(),
          password: form.password.value,
          password2: form.password2.value,
          code: form.code.value.trim(),
          invite: inviteFromUrl,
        },
      }, true);
      window.location.href = '/user/login.html?registered=1';
    } catch (err) {
      showErr(err.message);
      btn.disabled = false; btn.textContent = '注册';
    }
  });
})();