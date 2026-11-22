/* ============================================================
   调试浮层（管理端顶栏按钮 + 锚定展开面板）
   ------------------------------------------------------------
   交互：顶栏「日夜切换」按钮旁边放一个调试按钮；点击后以该按钮为锚点
        向外展开一块浮层面板（类似阿里云工单通知的展开方式），再点一次收起。
        点击面板外部区域也会收起。

   为什么改成这样（上一版的教训）：
   旧实现把面板插进 .main 末尾并让 body 变成「定高 + overflow:hidden」，
   结果 .main 里的三个子元素（#app-view / #register-view / 面板）争抢高度，
   #register-view 内容高又没有 flex 约束，把 #app-view 压成 0 高，
   **用户列表整块看不见**，而控制台没有任何报错——极难定位。
   现在面板是 position:absolute 的浮层，完全不参与文档流，
   页面布局与关闭调试时完全一致，不会再有挤压。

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
  var localErrors = [];   // 前端 JS 报错
  var serverErrors = [];  // 后端 4xx/5xx 记录
  var enabled = false;
  var open = false;
  var pollTimer = null;
  var csrf = null;

  // ---------------------------------------------------------- 样式
  var css = '' +
    /* 顶栏调试按钮：与 .theme-toggle 同一视觉语言 */
    '#dbg-btn{display:inline-flex;align-items:center;justify-content:center;gap:5px;height:28px;' +
    'padding:0 9px;border-radius:7px;border:1px solid var(--line);background:var(--bg-2);' +
    'color:var(--ink-dim);cursor:pointer;font-size:12px;font-family:inherit;line-height:1;' +
    'transition:color .15s,border-color .15s,background .15s,transform .14s;}' +
    '#dbg-btn:hover{color:var(--amber);border-color:var(--amber);background:rgba(var(--amber-rgb),.06);}' +
    '#dbg-btn:active{transform:scale(.95);}' +
    '#dbg-btn[aria-expanded="true"]{color:var(--amber);border-color:var(--amber);' +
    'background:rgba(var(--amber-rgb),.1);}' +
    '#dbg-btn .dbg-dot{width:6px;height:6px;border-radius:50%;background:var(--ok);flex:none;}' +
    '#dbg-btn .dbg-dot.warn{background:var(--amber);}' +
    '#dbg-btn .dbg-dot.err{background:var(--red);animation:dbg-pulse 1.4s infinite;}' +
    '#dbg-btn .dbg-n{font-variant-numeric:tabular-nums;font-weight:600;}' +
    '#dbg-btn .dbg-svg{width:13px;height:13px;fill:none;stroke:currentColor;stroke-width:2;' +
    'stroke-linecap:round;stroke-linejoin:round;}' +
    '@keyframes dbg-pulse{0%,100%{opacity:1}50%{opacity:.35}}' +

    /* 浮层容器：锚定在按钮下方，不参与文档流 */
    '#dbg-pop{position:fixed;z-index:120;width:min(560px,calc(100vw - 32px));' +
    'max-height:min(62vh,520px);display:none;flex-direction:column;overflow:hidden;' +
    'border-radius:12px;border:1px solid var(--line);background:var(--panel);' +
    'box-shadow:var(--shadow-lg);backdrop-filter:blur(14px);-webkit-backdrop-filter:blur(14px);}' +
    '#dbg-pop.is-open{display:flex;animation:dbg-in .16s ease-out;}' +
    '@keyframes dbg-in{from{opacity:0;transform:translateY(-6px) scale(.985);}' +
    'to{opacity:1;transform:none;}}' +
    /* 指向锚点按钮的小三角 */
    '#dbg-pop::before{content:"";position:absolute;top:-6px;right:22px;width:11px;height:11px;' +
    'background:var(--panel);border-left:1px solid var(--line);border-top:1px solid var(--line);' +
    'transform:rotate(45deg);}' +

    '.dbg-pop-head{display:flex;align-items:center;gap:9px;padding:11px 14px;flex:none;' +
    'border-bottom:1px solid var(--line-soft);}' +
    '.dbg-pop-title{font-weight:700;font-size:13px;color:var(--ink);}' +
    '.dbg-pop-sub{font-size:11.5px;color:var(--ink-faint);font-family:var(--mono);}' +
    '.dbg-pop-spacer{flex:1;}' +
    '.dbg-mini{padding:3px 9px;border-radius:6px;border:1px solid var(--line);background:transparent;' +
    'color:var(--ink-dim);cursor:pointer;font-size:11.5px;font-family:inherit;transition:all .14s;}' +
    '.dbg-mini:hover{color:var(--amber);border-color:var(--amber);background:rgba(var(--amber-rgb),.07);}' +
    '.dbg-close{width:24px;height:24px;padding:0;display:inline-flex;align-items:center;' +
    'justify-content:center;font-size:15px;line-height:1;}' +

    '.dbg-pop-body{padding:10px 14px 14px;overflow:auto;min-height:0;flex:1 1 auto;}' +
    '.dbg-sec{margin:10px 0 4px;color:var(--ink-faint);font-size:11px;letter-spacing:.4em;' +
    'text-transform:uppercase;}' +
    '.dbg-grp{margin:8px 0 3px;color:var(--ink-dim);font-size:12px;font-weight:600;}' +
    '.dbg-item{padding:7px 10px;margin:5px 0;border-left:3px solid var(--red);' +
    'background:rgba(var(--red-rgb),.06);border-radius:0 5px 5px 0;}' +
    '.dbg-item.warn{border-left-color:var(--amber);background:rgba(var(--amber-rgb),.06);}' +
    '.dbg-item .h{display:flex;gap:8px;flex-wrap:wrap;align-items:baseline;}' +
    '.dbg-item .t{color:var(--ink-faint);font-size:11px;font-family:var(--mono);}' +
    '.dbg-item .scr{color:var(--teal);font-weight:600;font-size:12px;}' +
    '.dbg-item .act{color:var(--mid);font-size:11.5px;}' +
    '.dbg-item .st{color:var(--red);font-weight:600;font-size:11.5px;}' +
    '.dbg-item .m{margin-top:4px;color:var(--ink);font-size:12.5px;white-space:pre-wrap;' +
    'word-break:break-all;line-height:1.55;}' +
    '.dbg-item .raw{margin-top:4px;color:var(--ink-faint);font-size:11px;white-space:pre-wrap;' +
    'word-break:break-all;max-height:110px;overflow:auto;font-family:var(--mono);' +
    'background:var(--bg-2);border-radius:5px;padding:6px 8px;}' +
    '.dbg-empty{color:var(--ink-faint);padding:22px 4px;text-align:center;font-size:12.5px;}';
  var style = document.createElement('style');
  style.textContent = css;
  document.head.appendChild(style);

  // ---------------------------------------------------------- 顶栏按钮
  var host = document.querySelector('.maintop-right');
  if (!host) return;

  var btn = document.createElement('button');
  btn.type = 'button';
  btn.id = 'dbg-btn';
  btn.setAttribute('aria-expanded', 'false');
  btn.setAttribute('aria-label', '调试面板');
  btn.title = '调试面板';
  btn.innerHTML = '<span class="dbg-dot"></span>' +
    '<svg class="dbg-svg" viewBox="0 0 24 24" aria-hidden="true">' +
    '<path d="M8 9h8M8 13h5"/><path d="M21 12a9 9 0 1 1-3.2-6.9"/>' +
    '<path d="M20 4v5h-5"/></svg>' +
    '<span class="dbg-n">0</span>';
  host.insertBefore(btn, host.firstChild);

  var dotEl = btn.querySelector('.dbg-dot');
  var countEl = btn.querySelector('.dbg-n');

  // ---------------------------------------------------------- 浮层
  var pop = document.createElement('div');
  pop.id = 'dbg-pop';
  pop.setAttribute('role', 'dialog');
  pop.setAttribute('aria-label', '调试面板');
  pop.innerHTML =
    '<div class="dbg-pop-head">' +
    '  <span class="dbg-pop-title">调试面板</span>' +
    '  <span class="dbg-pop-sub"></span>' +
    '  <span class="dbg-pop-spacer"></span>' +
    '  <button class="dbg-mini" data-act="refresh">刷新</button>' +
    '  <button class="dbg-mini" data-act="clear">清空</button>' +
    '  <button class="dbg-mini dbg-close" data-act="close" aria-label="关闭">✕</button>' +
    '</div>' +
    '<div class="dbg-pop-body"></div>';
  document.body.appendChild(pop);
  var bodyEl = pop.querySelector('.dbg-pop-body');
  var subEl = pop.querySelector('.dbg-pop-sub');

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
    dotEl.className = 'dbg-dot' + (total === 0 ? '' : (total >= 5 ? ' err' : ' warn'));
    subEl.textContent = enabled ? '已开启' : '未开启';
    if (!open) return;

    var html = '';
    var byScreen = {};
    serverErrors.forEach(function (e) {
      var k = e.screen || 'unknown';
      (byScreen[k] || (byScreen[k] = [])).push(e);
    });
    var screens = Object.keys(byScreen).sort();
    if (screens.length) {
      html += '<div class="dbg-sec">后端错误</div>';
      screens.forEach(function (k) {
        html += '<div class="dbg-grp">▸ ' + esc(k) + '（' + byScreen[k].length + '）</div>';
        byScreen[k].forEach(function (e) { html += renderItem(e, false); });
      });
    }
    if (localErrors.length) {
      html += '<div class="dbg-sec">前端 JS 报错（' + localErrors.length + '）</div>';
      localErrors.forEach(function (e) { html += renderItem(e, true); });
    }
    if (!html) {
      html = '<div class="dbg-empty">' +
        (enabled ? '暂无错误。面板已开启，正常请求不记录。' : '调试未开启，仅显示本页 JS 报错。') +
        '</div>';
    }
    bodyEl.innerHTML = html;
  }

  /** 把浮层定位到按钮正下方（右对齐，留出安全边距） */
  function place() {
    var r = btn.getBoundingClientRect();
    var w = pop.offsetWidth || 560;
    // 右侧对齐按钮，但不超出视口
    var left = r.right - w;
    var minLeft = 12;
    var maxLeft = window.innerWidth - w - 12;
    if (left < minLeft) left = minLeft;
    if (left > maxLeft) left = maxLeft;
    pop.style.left = Math.round(left) + 'px';
    // fixed 定位：直接用视口坐标，不需要叠加滚动偏移
    pop.style.top = Math.round(r.bottom + 9) + 'px';
  }

  function show() {
    open = true;
    pop.classList.add('is-open');
    btn.setAttribute('aria-expanded', 'true');
    place();
    loadServer();
    render();
  }

  function hide() {
    open = false;
    pop.classList.remove('is-open');
    btn.setAttribute('aria-expanded', 'false');
  }

  function toggle() { open ? hide() : show(); }

  // ---------------------------------------------------------- 网络
  function csrfHeaders() {
    return csrf
      ? { 'X-CSRF-Token': csrf, 'Content-Type': 'application/json' }
      : { 'Content-Type': 'application/json' };
  }

  function primeCsrf() {
    return fetch(API + '?route=csrf', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) { if (j && j.data && j.data.token) csrf = j.data.token; })
      .catch(function () {});
  }

  function loadServer() {
    return fetch(API + '?route=debug_log&limit=200', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) {
        if (j && j.ok && j.data && Array.isArray(j.data.entries)) {
          // 登录态探测（me/csrf 的 401）是正常行为，过滤掉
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
        enabled = !!(j && j.ok && j.data && +j.data.enabled === 1);
        // 未开启调试时隐藏按钮：顶栏只保留与当前状态相关的入口
        btn.style.display = enabled ? '' : 'none';
        if (enabled) loadServer();
        render();
        return enabled;
      })
      .catch(function () { btn.style.display = 'none'; return false; });
  }

  // ---------------------------------------------------------- 事件
  btn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    toggle();
  });

  pop.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var act = ev.target.getAttribute && ev.target.getAttribute('data-act');
    if (act === 'close') { hide(); return; }
    if (act === 'refresh') { loadServer(); return; }
    if (act === 'clear') {
      localErrors = [];
      fetch(API + '?route=debug_clear_log', {
        method: 'POST', credentials: 'same-origin', headers: csrfHeaders()
      }).then(function () { serverErrors = []; render(); })
        .catch(function () { render(); });
    }
  });

  // 点外部收起
  document.addEventListener('click', function () {
    if (open) hide();
  });

  // Esc 收起
  document.addEventListener('keydown', function (ev) {
    if (ev.key === 'Escape' && open) hide();
  });

  // fixed 定位：滚动时面板保持在按钮下方不动，只需在窗口尺寸变化时重算
  window.addEventListener('resize', function () { if (open) place(); });

  window.addEventListener('error', function (ev) {
    if (!enabled) return;
    localErrors.unshift({
      time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      level: 'ERROR',
      screen: (location.pathname.split('/').pop() || '').replace('.html', '') || 'page',
      msg: ev.message || 'JS 运行时错误',
      raw: (ev.filename || '') + ':' + (ev.lineno || '') +
        (ev.error && ev.error.stack ? '\n' + ev.error.stack : ''),
      status: 500
    });
    render();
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
  });

  primeCsrf();
  checkEnabled().then(function (on) {
    if (!on) {
      // 未开启时定期探测：管理员在设置页打开开关后，无需刷新页面即可出现按钮
      pollTimer = setInterval(function () {
        checkEnabled().then(function (nowOn) {
          if (nowOn && pollTimer) { clearInterval(pollTimer); pollTimer = null; }
        });
      }, 30000);
    }
  });
})();
