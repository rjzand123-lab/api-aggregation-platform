/* ============================================================
   调试面板（页面底部独立区域，非悬浮遮罩）
   ------------------------------------------------------------
   位置：挂在 .main 内部末尾，参与文档流，占据自己的高度。
        展开时把页面内容往上顶，不会覆盖任何内容。
   默认：折叠成一条细栏（约 34px），只显示状态与错误数。
   出错：自动展开并高亮。

   为什么要它：Go 侧原本只把调试信息塞进 JSON 的 debug 字段，
   管理员必须按 F12 翻响应体才看得到；PHP 侧一直有 HTML 浮层。

   数据来源：
     /api/admin.php?route=debug_status  开关是否开启
     /api/admin.php?route=debug_log     错误明细（按界面分组）
   ============================================================ */
(function () {
  'use strict';

  var sidebar = document.querySelector('[data-sidebar]');
  var isAdmin = sidebar && sidebar.getAttribute('data-sidebar') === 'admin';
  if (!isAdmin) return;

  var API = '/api/admin.php';
  var localErrors = [];
  var serverErrors = [];
  var expanded = false;
  var enabled = false;
  var pollTimer = null;

  var css = '' +
    // 应用外壳：开启调试时，把整页变成「定高 + 内容区内部滚动」。
    // 这样底部的调试面板就是永远可见的一块独立区域，不需要滚到页面末尾，
    // 也不会盖住内容——内容区自己变矮、自己滚动。
    'body.dbg-shell{overflow:hidden;height:100vh;}' +
    'body.dbg-shell .layout{height:100vh;min-height:0;overflow:hidden;}' +
    'body.dbg-shell .main{min-height:0;height:100%;overflow:hidden;}' +
    // 内容区：占满 maintop 与调试面板之间的空间，内部滚动
    'body.dbg-shell .main > #app-view{' +
    'flex:1 1 auto;min-height:0;overflow-y:auto;overflow-x:hidden;}' +
    '#dbg-panel{flex:none;width:100%;font:12px/1.55 ui-monospace,Menlo,Consolas,monospace;' +
    'background:rgba(16,20,29,.97);border-top:1px solid rgba(255,255,255,.16);color:#c9d1e0;' +
    'z-index:50;box-shadow:0 -2px 14px rgba(0,0,0,.35);display:flex;flex-direction:column;' +
    'max-height:44vh;}' +
    '#dbg-panel.dbg-off{display:none;}' +
    '.dbg-head{display:flex;align-items:center;gap:10px;padding:7px 16px;cursor:pointer;user-select:none;height:34px;box-sizing:border-box;flex:none;}' +
    '.dbg-head:hover{background:rgba(255,255,255,.045);}' +
    '.dbg-dot{width:8px;height:8px;border-radius:50%;background:#4ade80;flex:0 0 auto;}' +
    '.dbg-dot.warn{background:#fbbf24;}' +
    '.dbg-dot.err{background:#f87171;animation:dbg-pulse 1.4s infinite;}' +
    '@keyframes dbg-pulse{0%,100%{opacity:1}50%{opacity:.35}}' +
    '.dbg-title{font-weight:600;letter-spacing:.3px;color:#e5e7eb;}' +
    '.dbg-count{background:rgba(248,113,113,.18);color:#fca5a5;border-radius:10px;padding:1px 8px;font-size:11px;}' +
    '.dbg-count.ok{background:rgba(74,222,128,.15);color:#86efac;}' +
    '.dbg-spacer{flex:1;}' +
    '.dbg-btn{background:rgba(255,255,255,.07);border:1px solid rgba(255,255,255,.12);color:#c9d1e0;' +
    'border-radius:6px;padding:2px 9px;cursor:pointer;font-size:11px;font-family:inherit;}' +
    '.dbg-btn:hover{background:rgba(255,255,255,.14);}' +
    '.dbg-body{border-top:1px solid rgba(255,255,255,.1);padding:10px 16px 14px;' +
    'overflow:auto;min-height:0;flex:1 1 auto;}' +
    '.dbg-body.hide{display:none;}' +
    '.dbg-sec{margin:10px 0 5px;color:#8b96ab;font-size:11px;letter-spacing:.5px;}' +
    '.dbg-grp{margin:6px 0 2px;color:#c9d1e0;font-size:12px;font-weight:600;}' +
    '.dbg-item{padding:7px 10px;margin:5px 0;border-left:3px solid #f87171;background:rgba(248,113,113,.07);border-radius:0 5px 5px 0;}' +
    '.dbg-item.warn{border-left-color:#fbbf24;background:rgba(251,191,36,.07);}' +
    '.dbg-item .h{display:flex;gap:9px;flex-wrap:wrap;align-items:baseline;}' +
    '.dbg-item .t{color:#7d8798;font-size:11px;}' +
    '.dbg-item .scr{color:#93c5fd;font-weight:600;}' +
    '.dbg-item .act{color:#c4b5fd;}' +
    '.dbg-item .st{color:#fca5a5;font-weight:600;}' +
    '.dbg-item .m{margin-top:4px;color:#e5e7eb;white-space:pre-wrap;word-break:break-all;}' +
    '.dbg-item .raw{margin-top:4px;color:#9ca3af;font-size:11px;white-space:pre-wrap;word-break:break-all;max-height:120px;overflow:auto;}' +
    '.dbg-empty{color:#6b7280;padding:16px 4px;text-align:center;}' +
    '@media(max-width:820px){#dbg-panel{max-height:38vh;}}';
  var style = document.createElement('style');
  style.textContent = css;
  document.head.appendChild(style);

  // 挂载点：优先 .main 内部末尾（参与文档流，占位），
  // 找不到 .main 时退回 body 末尾，仍然参与文档流而非 fixed 悬浮。
  var host = document.querySelector('.main') || document.body;
  var bar = document.createElement('div');
  bar.id = 'dbg-panel';
  bar.className = 'dbg-off';
  bar.innerHTML =
    '<div class="dbg-head">' +
    '  <span class="dbg-dot"></span>' +
    '  <span class="dbg-title">调试面板</span>' +
    '  <span class="dbg-count ok">0</span>' +
    '  <span class="dbg-spacer"></span>' +
    '  <button class="dbg-btn" data-act="refresh">刷新</button>' +
    '  <button class="dbg-btn" data-act="clear">清空</button>' +
    '  <button class="dbg-btn" data-act="toggle">展开</button>' +
    '</div>' +
    '<div class="dbg-body hide"></div>';
  host.appendChild(bar);

  var dot = bar.querySelector('.dbg-dot');
  var countEl = bar.querySelector('.dbg-count');
  var bodyEl = bar.querySelector('.dbg-body');
  var toggleBtn = bar.querySelector('[data-act="toggle"]');

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function renderItem(e, isClient) {
    var cls = (e.status && e.status >= 500) || e.level === 'PANIC' ? '' : ' warn';
    return '<div class="dbg-item' + cls + '">' +
      '<div class="h">' +
      '<span class="t">' + esc(e.time || '') + '</span>' +
      '<span class="scr">' + esc(e.screen || 'unknown') + '</span>' +
      (e.action ? '<span class="act">' + esc(e.action) + '</span>' : '') +
      (e.status ? '<span class="st">' + esc(e.status) + '</span>' : '') +
      (isClient ? '<span class="st">JS</span>' : '') +
      '</div>' +
      '<div class="m">' + esc(e.msg || '') + '</div>' +
      (e.raw ? '<div class="raw">原始：' + esc(e.raw) + '</div>' : '') +
      (e.stack ? '<div class="raw">' + esc(String(e.stack).slice(0, 1200)) + '</div>' : '') +
      '</div>';
  }

  function render() {
    var total = localErrors.length + serverErrors.length;
    countEl.textContent = total;
    countEl.className = 'dbg-count' + (total === 0 ? ' ok' : '');
    dot.className = 'dbg-dot' + (total === 0 ? '' : (total >= 5 ? ' err' : ' warn'));
    if (!expanded) return;

    var html = '';
    var byScreen = {};
    serverErrors.forEach(function (e) {
      var k = e.screen || 'unknown';
      (byScreen[k] || (byScreen[k] = [])).push(e);
    });
    var screens = Object.keys(byScreen).sort();
    if (screens.length) {
      html += '<div class="dbg-sec">后端错误（按界面分组）</div>';
      screens.forEach(function (k) {
        html += '<div class="dbg-grp">▸ ' + esc(k) + '（' + byScreen[k].length + '）</div>';
        byScreen[k].forEach(function (e) { html += renderItem(e, false); });
      });
    }
    if (localErrors.length) {
      html += '<div class="dbg-sec">前端 JS 报错（' + localErrors.length + '）</div>';
      localErrors.forEach(function (e) { html += renderItem(e, true); });
    }
    if (!html) html = '<div class="dbg-empty">暂无错误。调试面板已开启，正常请求不记录。</div>';
    bodyEl.innerHTML = html;
  }

  function toggle() {
    expanded = !expanded;
    bodyEl.classList.toggle('hide', !expanded);
    toggleBtn.textContent = expanded ? '收起' : '展开';
    if (expanded) loadServer();
    render();
  }

  bar.querySelector('.dbg-head').addEventListener('click', function (ev) {
    if (ev.target.getAttribute('data-act')) return;
    toggle();
  });
  toggleBtn.addEventListener('click', function (ev) { ev.stopPropagation(); toggle(); });
  bar.querySelector('[data-act="refresh"]').addEventListener('click', function (ev) {
    ev.stopPropagation(); loadServer();
  });
  bar.querySelector('[data-act="clear"]').addEventListener('click', function (ev) {
    ev.stopPropagation();
    localErrors = [];
    fetch(API + '?route=debug_clear_log', { method: 'POST', credentials: 'same-origin', headers: csrfHeaders() })
      .then(function () { serverErrors = []; render(); })
      .catch(function () { render(); });
  });

  function csrfHeaders() {
    var t = window.__dbgCsrf;
    return t ? { 'X-CSRF-Token': t, 'Content-Type': 'application/json' } : { 'Content-Type': 'application/json' };
  }

  function primeCsrf() {
    return fetch(API + '?route=csrf', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) { if (j && j.data && j.data.token) window.__dbgCsrf = j.data.token; })
      .catch(function () {});
  }

  function loadServer() {
    return fetch(API + '?route=debug_log&limit=200', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) {
        if (j && j.ok && j.data && Array.isArray(j.data.entries)) {
          // 登录态探测（me/csrf 的 401）是正常行为，过滤历史残留
          serverErrors = j.data.entries.filter(function (e) {
            return !(e.status === 401 && (e.action === 'me' || e.action === 'csrf' || !e.action));
          });
          render();
        }
      })
      .catch(function () {});
  }

  function checkEnabled() {
    return fetch(API + '?route=debug_status', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) {
        var on = !!(j && j.ok && j.data && +j.data.enabled === 1);
        enabled = on;
        bar.classList.toggle('dbg-off', !on);
        document.body.classList.toggle('dbg-shell', on);
        if (on) loadServer();
        return on;
      })
      .catch(function () { bar.classList.add('dbg-off'); document.body.classList.remove('dbg-shell'); return false; });
  }

  window.addEventListener('error', function (ev) {
    if (!enabled) return;
    localErrors.unshift({
      time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      level: 'ERROR',
      screen: (location.pathname.split('/').pop() || '').replace('.html', '') || 'page',
      msg: ev.message || 'JS 运行时错误',
      raw: (ev.filename || '') + ':' + (ev.lineno || '') + (ev.error && ev.error.stack ? '\n' + ev.error.stack : ''),
      status: 500
    });
    render();
    if (!expanded) toggle();
  });

  window.addEventListener('unhandledrejection', function (ev) {
    if (!enabled) return;
    var reason = ev.reason;
    localErrors.unshift({
      time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      level: 'ERROR',
      screen: (location.pathname.split('/').pop() || '').replace('.html', '') || 'page',
      msg: (reason && reason.message) ? reason.message : String(reason),
      raw: (reason && reason.stack) || '',
      status: 500
    });
    render();
    if (!expanded) toggle();
  });

  primeCsrf();
  checkEnabled().then(function (on) {
    if (!on) {
      pollTimer = setInterval(function () {
        checkEnabled().then(function (nowOn) {
          if (nowOn && pollTimer) { clearInterval(pollTimer); pollTimer = null; }
        });
      }, 30000);
    }
  });
})();
