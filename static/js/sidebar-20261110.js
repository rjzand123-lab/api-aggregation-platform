/* ============================================================
   全站侧边栏 · 启动与汉堡抽屉
   职责：窄屏汉堡按钮/遮罩注入、抽屉开关、断点收起，以及 DOM 就绪后的渲染入口。
   关联：依赖 sidebar-data-20261110.js 与 sidebar-render-20261110.js。
   ============================================================ */
(function () {
  'use strict';

  var SETS = window.SidebarData.SETS;
  var render = window.SidebarRender.render;
  var closeAllMore = window.SidebarRender.closeAllMore;

  /* 窄屏汉堡抽屉：汉堡按钮注入顶栏左侧，遮罩注入 body；点击菜单项/遮罩/✕ 关闭 */
  function initDrawer(host) {
    var top = document.querySelector('.maintop');
    var mask = document.getElementById('nav-mask');
    if (!mask) {
      mask = document.createElement('div');
      mask.className = 'nav-mask';
      mask.id = 'nav-mask';
      document.body.appendChild(mask);
    }
    var hamburger = document.getElementById('nav-hamburger');
    if (!hamburger && top) {
      hamburger = document.createElement('button');
      hamburger.className = 'hamburger';
      hamburger.id = 'nav-hamburger';
      hamburger.type = 'button';
      hamburger.setAttribute('aria-label', '打开菜单');
      hamburger.innerHTML = '<span></span><span></span><span></span>';
      top.insertBefore(hamburger, top.firstChild);
    }
    var closeBtn = document.getElementById('nav-close');

    var close = function () {
      document.body.classList.remove('nav-open');
      if (hamburger) hamburger.classList.remove('is-open');
    };
    if (hamburger) hamburger.addEventListener('click', function () {
      var open = document.body.classList.toggle('nav-open');
      hamburger.classList.toggle('is-open', open);
    });
    if (mask) mask.addEventListener('click', close);
    if (closeBtn) closeBtn.addEventListener('click', close);
    // 点击任意导航项后自动关闭抽屉
    var nav = host.querySelector('.side-nav');
    if (nav) nav.addEventListener('click', function (e) {
      if (e.target.closest('.side-link')) close();
    });
    // 跨断点（回到桌面宽度）自动收起抽屉
    window.addEventListener('resize', function () {
      if (window.innerWidth > 900) close();
    });
  }

  function boot() {
    var host = document.querySelector('[data-sidebar]');
    if (!host) return;
    var cfg = SETS[host.getAttribute('data-sidebar')];
    if (!cfg) return;
    render(host, cfg);
    initDrawer(host);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
