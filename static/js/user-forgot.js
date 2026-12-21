/* ============================================================
   找回密码页（user/forgot.html）
   三步：1 填邮箱获取验证码 → 2 设置新密码 → 3 填验证码完成重置。
   验证码发送接口不暴露邮箱是否存在，统一提示「如果已注册」。
   ============================================================ */
'use strict';

(() => {
  const errBox = document.getElementById('err-box');
  const steps = Array.from(document.querySelectorAll('.reset-steps li'));
  const panels = {
    email: document.getElementById('step-email'),
    password: document.getElementById('step-password'),
    code: document.getElementById('step-code'),
  };
  const emailInput = document.getElementById('reset-email');
  const passwordInput = document.getElementById('reset-password');
  const password2Input = document.getElementById('reset-password2');
  const codeInput = document.getElementById('reset-code');
  const sendBtn = document.getElementById('reset-send');
  let email = '';
  let countdown = 0;
  let timer = null;

  function showErr(msg) {
    errBox.innerHTML = '<div class="alert err">' + App.esc(msg) + '</div>';
  }
  function showOK(msg) {
    errBox.innerHTML = '<div class="alert ok">' + App.esc(msg) + '</div>';
  }
  function clearMsg() { errBox.innerHTML = ''; }

  // 切换步骤面板与步骤条状态（step 为 1/2/3）
  function goStep(step) {
    Object.keys(panels).forEach((key, i) => {
      panels[key].style.display = (i + 1 === step) ? '' : 'none';
    });
    steps.forEach((li, i) => {
      li.classList.toggle('active', i + 1 === step);
      li.classList.toggle('done', i + 1 < step);
      const dot = li.querySelector('.step-dot');
      if (dot) dot.textContent = i + 1 < step ? '✓' : String(i + 1);
    });
  }

  function setBusy(btn, busy, text) {
    btn.disabled = busy;
    btn.textContent = text;
  }

  function validEmail(v) {
    return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(v);
  }
  function validPassword(v) {
    return v.length >= 8 && v.length <= 72 && /[A-Za-z]/.test(v) && /[0-9]/.test(v);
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

  async function sendCode() {
    clearMsg();
    const v = emailInput.value.trim();
    if (!validEmail(v)) { showErr('邮箱格式不正确'); return; }
    email = v;
    setBusy(sendBtn, true, '发送中…');
    try {
      await Api.call('/api/user?route=password_reset_send', {
        method: 'POST',
        body: { email: email },
      }, true);
      showOK('如果该邮箱已注册，重置验证码已发送，请查收邮件');
      startCountdown();
      goStep(2);
    } catch (err) {
      showErr(err.message);
      setBusy(sendBtn, false, '获取验证码');
    }
  }

  sendBtn.addEventListener('click', sendCode);

  document.getElementById('step-email').addEventListener('submit', function (e) {
    e.preventDefault();
    sendCode();
  });

  document.getElementById('step-password').addEventListener('submit', function (e) {
    e.preventDefault();
    clearMsg();
    const p = passwordInput.value;
    if (!validPassword(p)) { showErr('密码须为 8-72 位，且同时包含字母和数字'); return; }
    if (p !== password2Input.value) { showErr('两次输入的密码不一致'); return; }
    goStep(3);
    codeInput.focus();
  });

  document.getElementById('step-back').addEventListener('click', function (e) {
    e.preventDefault();
    clearMsg();
    goStep(2);
  });

  document.getElementById('step-email-edit').addEventListener('click', function (e) {
    e.preventDefault();
    clearMsg();
    goStep(1);
  });

  document.getElementById('reset-resend').addEventListener('click', function (e) {
    e.preventDefault();
    if (countdown > 0) return;
    sendCode();
  });

  document.getElementById('step-code').addEventListener('submit', async function (e) {
    e.preventDefault();
    clearMsg();
    const code = codeInput.value.trim();
    const p = passwordInput.value;
    if (!code) { showErr('请填写邮箱验证码'); return; }
    if (!validPassword(p)) { showErr('密码须为 8-72 位，且同时包含字母和数字'); return; }
    if (p !== password2Input.value) { showErr('两次输入的密码不一致'); return; }
    const btn = document.getElementById('reset-submit');
    setBusy(btn, true, '重置中…');
    try {
      await Api.call('/api/user?route=password_reset_confirm', {
        method: 'POST',
        body: { email: email, code: code, password: p, password2: p },
      }, true);
      showOK('密码重置成功，请使用新密码登录');
      document.getElementById('step-code').style.display = 'none';
      document.getElementById('reset-done').style.display = '';
      steps.forEach((li) => { li.classList.remove('active'); li.classList.add('done'); });
    } catch (err) {
      showErr(err.message);
      setBusy(btn, false, '完成重置');
    }
  });
})();