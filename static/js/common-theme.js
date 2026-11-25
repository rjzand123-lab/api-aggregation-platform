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

  document.addEventListener('DOMContentLoaded', boot);
  return { current, apply, toggle };
})();
