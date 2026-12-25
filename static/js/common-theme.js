/* ============================================================
   公共工具 · 页面外围能力（主题按钮挂载 / 铃铛 / 公告 / Api 等待 / 诊断）
   ------------------------------------------------------------
   本文件从 common.js 拆出（原文件 228 行 > 200 行硬上限）。App 工具集仍留在 common.js；
   两者无相互依赖，谁先加载都可以，但为保持既有习惯，各页面统一「common.js → common-theme.js」。

   2026-12-07 二次拆分：主题与配色的全部逻辑（data-theme / data-palette 的读写、
   按钮注入、图标同步）已迁到 theme-skin.js（ThemeSkin）。拆的依据是职责——
   那部分随「外观设计」变，本文件随「页面外围能力」变，两者改动的理由不同。
   本文件只负责：启动时调用 ThemeSkin.boot()、注入铃铛、加载公告、等 Api 就绪。

   对外契约不变：仍然导出 Theme { current, apply, toggle, getPalette, setPalette, waitApi }，
   调用方（user-notice-bell.js 的 Theme.waitApi）无需改动。
   加载顺序：theme-skin.js 必须在本文件之前。
   ============================================================ */
'use strict';

const Theme = (() => {
  const KEY = 'apigw-theme';
  const LIGHT = 'light', DARK = 'dark';

  // 外观相关全部委托给 ThemeSkin（见 theme-skin.js）。这里只做转发，
  // 让调用方继续用 Theme.xxx，不必感知拆分。
  const skin = typeof ThemeSkin !== 'undefined' ? ThemeSkin : null;

  /** 当前全局资源版本号：读页面 head 的 meta（服务端输出页面时注入） */
  function assetVersion() {
    const m = document.querySelector('meta[name="asset-version"]');
    return m ? m.getAttribute('content') || '' : '';
  }
  /** 给 /static/ 资源地址拼上全局版本号，避免动态加载的脚本被长缓存挡住 */
  function assetUrl(path) {
    const v = assetVersion();
    if (!v || path.indexOf('/static/') !== 0) return path;
    return path + (path.indexOf('?') >= 0 ? '&' : '?') + 'v=' + encodeURIComponent(v);
  }

  function current() { return skin ? skin.current() : (document.documentElement.getAttribute('data-theme') === LIGHT ? LIGHT : DARK); }
  function apply(theme) { if (skin) skin.apply(theme); }
  function toggle() { if (skin) skin.toggle(); }
  function getPalette() { return skin ? skin.getPalette() : 'rose'; }
  function setPalette(name) { return skin ? skin.setPalette(name) : getPalette(); }

  /** 注入通知铃铛：与主题按钮同在 .maintop-right，同一处注入保证顺序 */
  function bootBell() {
    if (!document.querySelector('.maintop-right')) return;
    addCss('notice-bell-css', assetUrl('/static/css/user-notice-bell.css'));
    const inject = () => {
      if (window.NoticeBell) { window.NoticeBell.boot(); return; }
      const s = document.createElement('script');
      s.src = assetUrl('/static/js/user-notice-bell.js');
      s.onload = () => {
        if (debugOn()) diag('铃铛脚本已加载，NoticeBell = ' + typeof window.NoticeBell);
        if (window.NoticeBell) window.NoticeBell.boot();
      };
      // 失败不能完全静默：权限 600 导致 404 时页面什么都不显示、也看不到报错，排查成本极高。
      s.onerror = () => { if (debugOn()) diag('铃铛脚本加载失败：' + s.src); };
      document.body.appendChild(s);
    };
    inject();
  }

  /** 注入一个样式表（幂等） */
  function addCss(id, href) {
    if (document.getElementById(id)) return;
    const l = document.createElement('link');
    l.id = id;
    l.rel = 'stylesheet';
    l.href = href;
    document.head.appendChild(l);
  }

  /** 加载站内公告（必须出现在所有用户端页面，不能只挂概览与购买页） */
  function bootAnnouncements() {
    if (!document.querySelector('.maintop-right')) return;
    addCss('announcements-css', assetUrl('/static/css/user-announcements.css'));
    // 正文标记样式（**加粗** / ==高亮==）：铃铛详情与弹窗共用
    addCss('announce-format-css', assetUrl('/static/css/announce-format.css'));
    // 标记解析器须先于公告脚本就绪，故串行加载
    if (!window.AnnounceFormat) {
      const fs = document.createElement('script');
      fs.src = assetUrl('/static/js/announce-format.js');
      fs.onload = bootAnnouncements;
      fs.onerror = () => { /* 静默：无解析器时退回纯文本 */ };
      document.body.appendChild(fs);
      return;
    }
    if (window.UserAnnouncements) { deferAnnounceLoad(); return; }
    const s = document.createElement('script');
    s.src = assetUrl('/static/js/user-announcements.js');
    s.onload = deferAnnounceLoad;
    s.onerror = () => { /* 静默：公告不是关键路径 */ };
    document.body.appendChild(s);
  }

  /** 等 Api 就绪后再拉公告：本文件排在 api.js 之前，必须轮询等待。 */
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

  /** 诊断开关（2026-12-06）：根因是文件权限 600 致脚本 404 且被 onerror 静默吞掉。
      打开：控制台 localStorage.setItem('apigw-notice-debug','1'); reload()

      ## 2026-12-08：诊断信息不再写 console（需求原话「F12 之后不要显示
      [notice] bootAll…」）

      这些东西（bootAll / 铃铛脚本已加载 / boot；host=）本来就是给我们自己
      排查用的，写进 F12 只会让真正的报错淹在一堆 [notice] 里。现在改成
      写进 window.__noticeLog 数组：需要时在控制台敲 __noticeLog 就能看到，
      而控制台默认一条都不输出。 */
  function debugOn() {
    try { return localStorage.getItem('apigw-notice-debug') === '1'; } catch (e) { return false; }
  }

  /** 诊断信息入内存队列，不写 console（见 debugOn 的说明） */
  function diag(msg, extra) {
    if (!window.__noticeLog) window.__noticeLog = [];
    window.__noticeLog.push([msg, extra === undefined ? '' : extra]);
  }

  /**
   * 是否用户端页面。**必须有这个判断**（2026-12-06 踩过严重 bug）：后台与用户端共用本文件、
   * 后台同样有 .maintop-right，不区分会让铃铛去拉 user.php → 401 → 跳 login.html →
   * **表现为「登录后立刻被踢回登录页」**。判据用 [data-sidebar]。
   */
  function isUserSide() {
    const el = document.querySelector('[data-sidebar]');
    return !!el && el.getAttribute('data-sidebar') === 'user';
  }

  function bootAll() {
    window.__noticeDebug = debugOn();
    if (window.__noticeDebug) {
      diag('bootAll；maintop-right = ' + !!document.querySelector('.maintop-right')
        + ' 用户端 = ' + isUserSide());
    }
    // 外观（主题 + 配色）委托 ThemeSkin；它缺失时（脚本没加载）页面仍能用内联脚本回放的主题
    if (skin) skin.boot();
    // 铃铛与公告只属于用户端：后台没有这两个接口的会话
    if (!isUserSide()) return;
    bootBell();
    bootAnnouncements();
  }

  document.addEventListener('DOMContentLoaded', bootAll);
  return { current, apply, toggle, getPalette, setPalette, waitApi };
})();
