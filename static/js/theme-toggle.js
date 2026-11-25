/* ============================================================
   公开页 · 日夜主题切换按钮（首页 / 文档中心 / 自用版共用）
   ------------------------------------------------------------
   为什么抽成公共模块：这段逻辑原本在 home.js 与 pricing.js 里各有一份，
   两份**已经漂移**了——home.js 会写入图标 innerHTML，pricing.js 只设
   aria-pressed 从不写图标，于是文档中心的切换按钮是个空白方块
   （用户反馈「日夜切换按钮图标不显示」）。

   根因不是 CSS，而是「同一件事写了两遍、其中一遍漏了一半」。
   收口成一份后，两页不可能再出现图标不一致。

   约定（与 site-header.js 配套）：
     site-header.js 只输出一个空 <button id="theme-toggle">，
     图标由本模块按当前主题注入——图标含义是「点它会切到哪」：
       当前夜间 → 显示太阳（点了变日间）
       当前日间 → 显示月亮（点了变夜间）

   依赖：无
   ============================================================ */
'use strict';

const ThemeToggle = (() => {

  const ICONS = {
    sun: '<svg viewBox="0 0 24 24" aria-hidden="true">' +
      '<circle cx="12" cy="12" r="4"/>' +
      '<path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>',
    moon: '<svg viewBox="0 0 24 24" aria-hidden="true">' +
      '<path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8z"/></svg>'
  };

  const KEY = 'apigw-theme';

  function isLight() {
    return document.documentElement.getAttribute('data-theme') === 'light';
  }

  /** 初始化：填充图标并绑定点击。没有该按钮的页面静默跳过。 */
  function init(btnID) {
    const btn = document.getElementById(btnID || 'theme-toggle');
    if (!btn) return;

    const sync = () => {
      const light = isLight();
      // 图标表示「点击后的结果」：日间时显示月亮
      btn.innerHTML = light ? ICONS.moon : ICONS.sun;
      btn.setAttribute('aria-pressed', light ? 'true' : 'false');
      const label = light ? '切换到夜间模式' : '切换到日间模式';
      btn.setAttribute('aria-label', label);
      btn.setAttribute('title', label);
    };

    sync();
    btn.addEventListener('click', () => {
      const light = isLight();
      if (light) document.documentElement.removeAttribute('data-theme');
      else document.documentElement.setAttribute('data-theme', 'light');
      try { localStorage.setItem(KEY, light ? 'dark' : 'light'); } catch (e) {}
      sync();
    });
  }

  return { init };
})();
