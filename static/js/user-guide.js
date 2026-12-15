/* ============================================================
   个人中心 · 接入指南（user/guide.html）
   正文是静态 HTML，这里只做三件事：登录校验、真实域名填充、代码块复制
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) { return; }
  UserCommon.bindLogout();
  document.getElementById('top-user').textContent = me.nickname || me.username;

  const ROOT = location.protocol + '//' + location.host;
  document.querySelectorAll('.api-base').forEach(el => { el.textContent = ROOT + '/v1'; });
  document.querySelectorAll('.api-root').forEach(el => { el.textContent = ROOT; });

  document.querySelectorAll('.gcode').forEach(box => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'g-copy';
    btn.textContent = '复制';
    btn.addEventListener('click', () => App.copyText(box.querySelector('pre').innerText));
    box.appendChild(btn);
  });
})();
