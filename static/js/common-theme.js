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

  /**
   * 注入通知铃铛（2026-12-06）
   *
   * 为什么在这里动态加载而不是改 11 个 html 各加一行 script：
   *   1. 铃铛与主题按钮是同一个位置（.maintop-right）的邻居，
   *      由同一处负责注入才能保证顺序稳定（铃铛在主题按钮左边）
   *   2. 用户端 11 个页面都有 maintop，逐个加漏一个就少一个入口，
   *      而且以后新增页面还要记得加
   *
   * 只在 .maintop-right 存在时加载：登录页没有它，也就不需要铃铛。
   * 脚本加载失败静默——通知不是关键路径，不能因此让页面报错。
   */
  function bootBell() {
    if (!document.querySelector('.maintop-right')) return;
    // 样式也动态注入：与脚本同理，避免为一行 link 改 11 个 html
    if (!document.getElementById('notice-bell-css')) {
      const l = document.createElement('link');
      l.id = 'notice-bell-css';
      l.rel = 'stylesheet';
      l.href = '/static/css/user-notice-bell.css';
      document.head.appendChild(l);
    }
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

  /**
   * 加载站内公告（2026-12-06）
   *
   * 为什么要在这里统一加载：公告弹窗必须出现在**所有**登录后页面，
   * 不能只挂在概览与购买页——用户从钱包、密钥、日志页进来同样要被告知。
   * 逐个 html 加 script 会漏，且新增页面还要记得加。
   *
   * 与铃铛同样只在 .maintop-right 存在时加载：登录页没有它，
   * 也就不该弹公告（未登录用户不是公告的目标读者）。
   */
  function bootAnnouncements() {
    if (!document.querySelector('.maintop-right')) return;
    if (!document.getElementById('announcements-css')) {
      const l = document.createElement('link');
      l.id = 'announcements-css';
      l.rel = 'stylesheet';
      l.href = '/static/css/user-announcements.css';
      document.head.appendChild(l);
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

  /**
   * 等 Api 就绪（内联版，避免多一个请求依赖）
   *
   * 与 api-wait.js 功能相同，但这里内联：common-theme.js 是被所有页面
   * 同步引入的基础脚本，若它再去动态加载另一个脚本，会多一次往返，
   * 反而拖慢首屏。
   */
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

  function bootAll() {
    window.__noticeDebug = debugOn();
    if (window.__noticeDebug) {
      const host = document.querySelector('.maintop-right');
      console.info('[notice] bootAll 开始；maintop-right =', host ? '存在' : '不存在');
    }
    boot();
    bootBell();
    bootAnnouncements();
  }

  document.addEventListener('DOMContentLoaded', bootAll);
  return { current, apply, toggle, waitApi };
})();
