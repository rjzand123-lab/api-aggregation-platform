/* ============================================================
   公共工具 · 主题切换（日间/夜间，localStorage 持久化）
   ------------------------------------------------------------
   本文件从 common.js 拆出（原文件 228 行 > 200 行硬上限）。
   App 工具集仍留在 common.js；Theme 与 App 无相互依赖，
   拆开后 common.js 与 common-theme.js 谁先加载都可以，
   但为保持既有习惯，各页面统一「common.js → common-theme.js」。

   - 夜间（默认）：近黑蓝 + 信号琥珀
   - 日间：樱花粉（html[data-theme="light"]）
   防闪烁：各页面 <head> 内联脚本先行写入 data-theme，
   此模块负责按钮注入与点击切换。
   ============================================================ */
'use strict';

const Theme = (() => {
  const KEY = 'apigw-theme';
  const LIGHT = 'light', DARK = 'dark';
  const ICONS = {
    [DARK]: '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>',
    [LIGHT]: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8z"/></svg>'
  };

  /** 读取用户上次选择（失效兜底为夜间） */
  function current() {
    return document.documentElement.getAttribute('data-theme') === LIGHT ? LIGHT : DARK;
  }

  function apply(theme) {
    document.documentElement.setAttribute('data-theme', theme);
    try { localStorage.setItem(KEY, theme); } catch (e) { /* 隐私模式忽略 */ }
    const btn = document.getElementById('theme-toggle');
    // 图标 = 点击后可切换到的目标主题
    if (btn) btn.innerHTML = theme === DARK ? ICONS[LIGHT] : ICONS[DARK];
  }

  function toggle() {
    apply(current() === DARK ? LIGHT : DARK);
  }

  function boot() {
    // 与 <head> 内联脚本一致：恢复用户选择
    let saved = null;
    try { saved = localStorage.getItem(KEY); } catch (e) {}
    if (saved === LIGHT || saved === DARK) apply(saved);
    else apply(DARK);

    // 注入切换按钮：优先 maintop-right，其次登录页（固定右上角）
    let host = document.querySelector('.maintop-right');
    if (!host) host = document.querySelector('.login-wrap');
    if (!host || document.getElementById('theme-toggle')) return;
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.id = 'theme-toggle';
    btn.className = 'theme-toggle' + (host.classList.contains('login-wrap') ? ' theme-toggle-fixed' : '');
    btn.setAttribute('aria-label', current() === DARK ? '切换到日间模式' : '切换到夜间模式');
    btn.title = '切换主题';
    btn.innerHTML = current() === DARK ? ICONS[LIGHT] : ICONS[DARK];
    btn.addEventListener('click', toggle);
    host.insertBefore(btn, host.firstChild);
  }

  /** 注入通知铃铛：与主题按钮同在 .maintop-right，同一处注入保证顺序 */
  function bootBell() {
    if (!document.querySelector('.maintop-right')) return;
    addCss('notice-bell-css', '/static/css/user-notice-bell.css');
    const inject = () => {
      if (window.NoticeBell) { window.NoticeBell.boot(); return; }
      const s = document.createElement('script');
      s.src = '/static/js/user-notice-bell.js';
      s.onload = () => {
        if (debugOn()) console.info('[notice] 铃铛脚本已加载，NoticeBell =', typeof window.NoticeBell);
        if (window.NoticeBell) window.NoticeBell.boot();
      };
      // 加载失败不能完全静默：权限 600 导致 404 时，页面上什么都不显示
      // 也看不到报错，排查成本极高（2026-12-06 踩过）。只在调试开关打开时提示。
      s.onerror = () => {
        if (debugOn()) console.error('[notice] 铃铛脚本加载失败：', s.src);
      };
      document.body.appendChild(s);
    };
    inject();
  }

  /** 加载站内公告（必须出现在所有用户端页面，不能只挂概览与购买页） */
  /** 注入一个样式表（幂等） */
  function addCss(id, href) {
    if (document.getElementById(id)) return;
    const l = document.createElement('link');
    l.id = id;
    l.rel = 'stylesheet';
    l.href = href;
    document.head.appendChild(l);
  }

  function bootAnnouncements() {
    if (!document.querySelector('.maintop-right')) return;
    addCss('announcements-css', '/static/css/user-announcements.css');
    // 正文标记样式（**加粗** / ==高亮==）：铃铛详情与弹窗共用
    addCss('announce-format-css', '/static/css/announce-format.css');
    // 标记解析器须先于公告脚本就绪，故串行加载
    if (!window.AnnounceFormat) {
      const fs = document.createElement('script');
      fs.src = '/static/js/announce-format.js';
      fs.onload = bootAnnouncements;
      fs.onerror = () => { /* 静默：无解析器时退回纯文本 */ };
      document.body.appendChild(fs);
      return;
    }
    if (window.UserAnnouncements) { deferAnnounceLoad(); return; }
    const s = document.createElement('script');
    s.src = '/static/js/user-announcements.js';
    s.onload = deferAnnounceLoad;
    s.onerror = () => { /* 静默：公告不是关键路径 */ };
    document.body.appendChild(s);
  }

  /**
   * 等 Api 就绪后再拉公告（2026-12-06 修）
   *
   * 本文件在页面里排在 api.js **之前**（各页面统一顺序：
   * common.js → common-modal.js → common-theme.js → api.js）。
   * 而 UserAnnouncements.load() 第一句是 if (!window.Api) return，
   * 若在 api.js 加载前调用，会静默返回、永远不加载数据。
   *
   * 这就是「后台有公告、铃铛却显示没有通知」的真正原因：
   * 铃铛与公告的 load() 都在 Api 就绪前就被调了。
   *
   * 修法：轮询等 Api 出现（最多 3 秒），就绪后再拉。
   * 不用 DOMContentLoaded 是因为 api.js 可能在那之后才执行完。
   */
  function deferAnnounceLoad() {
    waitApi(() => {
      if (window.UserAnnouncements) window.UserAnnouncements.load();
    });
  }

  /** 等 Api 就绪（内联：本文件是同步引入的基础脚本，不该再引外部依赖） */
  function waitApi(fn) {
    let tries = 0;
    const tick = () => {
      // **不能用 window.Api**：Api 是顶层 const，不挂到 window 上，
      // window.Api 恒为 undefined，这个轮询会永远等不到而静默放弃。
      if (typeof Api !== 'undefined' && Api.call) { fn(); return; }
      if (++tries > 60) return;
      setTimeout(tick, 50);
    };
    tick();
  }

  /**
   * 诊断开关（2026-12-06）
   *
   * 铃铛「不显示也不报错」排查了很久，根因是文件权限 600 导致脚本 404
   * 且被 onerror 静默吞掉。为让下次同类问题一眼可见，这里保留一个
   * 可随时打开的诊断：浏览器控制台执行
   *
   *     localStorage.setItem('apigw-notice-debug','1'); location.reload()
   *
   * 关掉：localStorage.removeItem('apigw-notice-debug')
   */
  function debugOn() {
    try { return localStorage.getItem('apigw-notice-debug') === '1'; } catch (e) { return false; }
  }

  /**
   * 是否用户端页面
   *
   * **必须有这个判断**（2026-12-06 踩过严重 bug）：本文件被后台
   * （yqapi/*.html）与用户端（user/*.html）共用，后台同样有
   * .maintop-right。若不区分，铃铛与公告会在后台去拉 user.php 接口，
   * 管理员没有用户端会话 → 401 → api.js 跳 login.html →
   * **表现为「登录后立刻被踢回登录页」**。
   *
   * 判据用 [data-sidebar]：用户端为 user，后台为 admin。
   */
  function isUserSide() {
    const el = document.querySelector('[data-sidebar]');
    return !!el && el.getAttribute('data-sidebar') === 'user';
  }

  function bootAll() {
    window.__noticeDebug = debugOn();
    if (window.__noticeDebug) {
      console.info('[notice] bootAll；maintop-right =',
        !!document.querySelector('.maintop-right'), '用户端 =', isUserSide());
    }
    boot();
    // 铃铛与公告只属于用户端：后台没有这两个接口的会话
    if (!isUserSide()) return;
    bootBell();
    bootAnnouncements();
  }

  document.addEventListener('DOMContentLoaded', bootAll);
  return { current, apply, toggle, waitApi };
})();
