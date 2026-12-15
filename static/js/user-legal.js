/* 协议页公共：主题按钮、登录态顶栏与退出（未登录时保持登录链接） */
(function () {
  'use strict';
  try { if (typeof ThemeSkin !== 'undefined') ThemeSkin.boot(); } catch (e) {}

  function bindLogout() {
    var out = document.getElementById('logout-btn');
    if (!out) return;
    out.addEventListener('click', function (ev) {
      ev.preventDefault();
      fetch('/api/user?route=csrf', { credentials: 'same-origin' })
        .then(function (r) { return r.json(); })
        .then(function (c) {
          return fetch('/api/user?route=logout', {
            method: 'POST', credentials: 'same-origin',
            headers: { 'X-CSRF-Token': (c && c.data && c.data.token) || '' }
          });
        })
        .catch(function () {})
        .then(function () { location.href = '/user/login.html'; });
    });
  }

  fetch('/api/user?route=me', { credentials: 'same-origin' })
    .then(function (r) { return r.ok ? r.json() : null; })
    .then(function (j) {
      if (!j || !j.ok || !j.data) return;
      var me = j.data;
      var u = document.getElementById('top-user');
      var out = document.getElementById('logout-btn');
      if (u) u.textContent = me.nickname || me.username;
      if (out) { out.textContent = '退出'; out.href = '#'; bindLogout(); }
    })
    .catch(function () {});
})();
