/* ============================================================
   调试浮层（管理端顶栏按钮 + 锚定展开面板）
   ------------------------------------------------------------
   本文件从原 debug-overlay.js 拆出（原文件 352 行 > 200 行硬上限）。
   拆分结果（均须先于本文件加载）：
     debug-overlay-css.js    面板与按钮的 CSS 文本（window.DbgOverlayCss）
     debug-overlay-render.js 错误条目/分组列表渲染（window.DbgOverlayRender）
     debug-overlay-net.js    debug_status / debug_log / csrf 通信（window.DbgOverlayNet）
   本文件负责：状态、DOM 构建、定位、事件绑定、全局错误捕获与轮询。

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
   ============================================================ */
(function () {
  'use strict';

  var sidebar = document.querySelector('[data-sidebar]');
  // 管理端与用户端都启用调试浮层（2026-12-24）：只要开了调试模式，
  // 两端的错误都应该看得见，不再只在管理端生效。
  if (!sidebar) return;

  // 共享状态：渲染模块（render）与网络模块（net）都读它，本文件负责维护
  // 跨页保留与显示过滤：见 debug-overlay-store.js（本文件已达 200 行目标线，
  // 这两块是纯存储逻辑，与 DOM/事件无关，拆出去更清楚）
  var persisted = window.DbgOverlayStore.loadErrors();

  var st = {
    localErrors: persisted.local,   // 前端 JS 报错（含上一页留下的）
    serverErrors: persisted.server, // 后端 4xx/5xx 记录
    filters: window.DbgOverlayStore.loadFilters(), // 显示哪些类别（localStorage 长期记住）
    enabled: false,
    open: false,
    pollTimer: null,
    csrf: null,
    btn: null, countEl: null, dotEl: null, subEl: null, bodyEl: null,
    render: function () {
      window.DbgOverlayRender.render(st);
      // 渲染即落盘：报错发生的时机比「关页面」更可靠
      window.DbgOverlayStore.saveErrors(st);
    },
  };

  // ---------------------------------------------------------- 样式
  var style = document.createElement('style');
  style.textContent = window.DbgOverlayCss;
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
  st.btn = btn; st.dotEl = dotEl; st.countEl = countEl;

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
  st.bodyEl = pop.querySelector('.dbg-pop-body');
  st.subEl = pop.querySelector('.dbg-pop-sub');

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
    st.open = true;
    pop.classList.add('is-open');
    btn.setAttribute('aria-expanded', 'true');
    place();
    // 先把跨页留下的渲染出来（立刻有内容，不用等网络），再拉最新的
    st.render();
    // 先问一次「当前是哪一版」：旧程序时面板顶部会变红提示，
    // 免得又出现「页面是新的、接口说未知」这种让人摸不着头脑的情况
    window.DbgOverlayNet.fetchVersion().then(function () { st.render(); });
    window.DbgOverlayNet.loadServer(st);
  }

  function hide() {
    st.open = false;
    pop.classList.remove('is-open');
    btn.setAttribute('aria-expanded', 'false');
  }

  function toggle() { st.open ? hide() : show(); }

  // ---------------------------------------------------------- 事件
  btn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    toggle();
  });

  pop.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var act = ev.target.getAttribute && ev.target.getAttribute('data-act');
    if (act === 'close') { hide(); return; }
    if (act === 'refresh') { window.DbgOverlayNet.loadServer(st); return; }
    if (act === 'clear') { window.DbgOverlayNet.clearLog(st); }
  });

  // 「显示哪些错误」的复选框：委托在面板上（列表会整块重绘，逐框绑定会失效）
  pop.addEventListener('change', function (ev) {
    var el = ev.target;
    if (!el || !el.getAttribute) return;
    var kind = el.getAttribute('data-kind');
    if (!kind) return;
    st.filters[kind] = !!el.checked;
    window.DbgOverlayStore.saveFilters(st.filters);
    st.render();
  });

  // 点外部收起
  document.addEventListener('click', function () {
    if (st.open) hide();
  });

  // Esc 收起
  document.addEventListener('keydown', function (ev) {
    if (ev.key === 'Escape' && st.open) hide();
  });

  // fixed 定位：滚动时面板保持在按钮下方不动，只需在窗口尺寸变化时重算
  window.addEventListener('resize', function () { if (st.open) place(); });

  // ---------------------------------------------------------- JS 报错上报
  // 2026-12-08：刷新后仍保留 JS 报错，POST debug_report 写进服务端 debug.log。
  // 上报失败一律静默：排查工具自己不能变成新的故障源。
  // 上报前缀跟当前端走（用户端走 /api/user，见 userapi_debug.go）
  var REPORT_API = (sidebar && sidebar.getAttribute('data-sidebar') === 'user') ? '/api/user' : '/api/admin';

  function reportError(e) {
    try {
      fetch(REPORT_API + '?route=debug_report', {
        method: 'POST',
        credentials: 'same-origin',
        headers: window.DbgOverlayNet.csrfHeaders(st),
        body: JSON.stringify({
          screen: e.screen, action: 'runtime', path: location.pathname,
          msg: e.msg, raw: e.raw, stack: e.stack || ''
        })
      }).catch(function () {});
    } catch (err) { /* 静默 */ }
  }

  function pushLocal(e) {
    st.localErrors.unshift(e);
    reportError(e);
    st.render();
  }

  window.addEventListener('error', function (ev) {
    if (!st.enabled) return;
    pushLocal({
      time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      level: 'ERROR',
      screen: (location.pathname.split('/').pop() || '').replace('.html', '') || 'page',
      msg: ev.message || 'JS 运行时错误',
      raw: (ev.filename || '') + ':' + (ev.lineno || '') +
        (ev.error && ev.error.stack ? '\n' + ev.error.stack : ''),
      stack: (ev.error && ev.error.stack) || '',
      status: 500
    });
  });

  window.addEventListener('unhandledrejection', function (ev) {
    if (!st.enabled) return;
    var reason = ev.reason;
    pushLocal({
      time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      level: 'ERROR',
      screen: (location.pathname.split('/').pop() || '').replace('.html', '') || 'page',
      msg: (reason && reason.message) ? reason.message : String(reason),
      raw: (reason && reason.stack) || '',
      stack: (reason && reason.stack) || '',
      status: 500
    });
  });

  /* 对外暴露一个上报入口：让 api.js 把「接口报错」也送进面板。
     ------------------------------------------------------------
     为什么必须这样（2026-12-08 用户报的问题）：
     用户说「未知接口这种报错我在调试那里根本就看不见」。

     原因是采集面有缺口——面板只监听 window.onerror 和 unhandledrejection，
     而接口错误走的是 Api.request 里的 throw，随后被调用方的 try/catch 接住
     （Api.call 自己就 catch 了，还弹了轻提示）。**被接住的异常两个全局钩子
     都不会触发**，于是这类错误从来没进过面板。

     而接口报错恰恰是最常见的错误类型。所以这里开一个显式入口，
     由 api.js 在构造出 Error 之后主动上报。 */
  window.DbgOverlay = {
    reportApiError: function (e) {
      if (!st.enabled) return;
      pushLocal({
        time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
        level: (e.status && e.status >= 500) ? 'ERROR' : 'WARN',
        screen: (location.pathname.split('/').pop() || '').replace('.html', '') || 'page',
        action: e.action || 'api',
        msg: e.msg || '接口报错',
        raw: e.raw || '',
        stack: '',
        status: e.status || 0
      });
    },
    /* 统一逻辑异常上报入口（2026-12-24）。
       ------------------------------------------------------------
       用户的要求：调试模式要成为所有错误的收口——只要经过前端，任何
       错误（不只是抛异常/接口失败，还包括「接口成功但前端判错、只弹了
       一句失败提示」的静默失败）都要能在调试面板里看到。

       为什么单独开这个入口：像 qoder 面板那种 r.ok 判断写错的情形，
       后端返回 200 成功、前端没抛异常，三个原有采集钩子全都不触发，
       只剩一句 App.flash(..., true) / tip(..., true) 的提示文本。
       凡是走错误提示的地方，都应调用本入口上报，归进「逻辑异常」组。 */
    reportLogic: function (msg, detail, action) {
      if (!st.enabled) return;
      var screen = (location.pathname.split('/').pop() || '').replace('.html', '') || 'page';
      var text = String(msg || '');
      if (detail) text += (text ? '｜' : '') + String(detail);
      pushLocal({
        time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
        level: 'LOGIC',
        screen: screen,
        action: action || 'ui',
        msg: text,
        raw: detail || '',
        stack: '',
        status: 0
      });
      // 落服务端 debug.log（LOGIC 级别），刷新后仍在
      try {
        fetch(REPORT_API + '?route=debug_logic', {
          method: 'POST',
          credentials: 'same-origin',
          headers: window.DbgOverlayNet.csrfHeaders(st),
          body: JSON.stringify({
            screen: screen, action: action || 'ui', path: location.pathname,
            msg: String(msg || '').slice(0, 500), raw: String(detail || '').slice(0, 4000)
          })
        }).catch(function () {});
      } catch (err) { /* 静默 */ }
    }
  };

  window.DbgOverlayNet.primeCsrf(st);
  window.DbgOverlayNet.checkEnabled(st).then(function (on) {
    if (!on) {
      // 未开启时定期探测：管理员在设置页打开开关后，无需刷新页面即可出现按钮
      st.pollTimer = setInterval(function () {
        window.DbgOverlayNet.checkEnabled(st).then(function (nowOn) {
          if (nowOn && st.pollTimer) { clearInterval(st.pollTimer); st.pollTimer = null; }
        });
      }, 30000);
    }
  });
})();