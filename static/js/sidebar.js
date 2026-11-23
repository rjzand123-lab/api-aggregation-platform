/* ============================================================
   全站侧边栏 · 启动与汉堡抽屉
   职责：窄屏汉堡按钮/遮罩注入、抽屉开关、断点收起，以及 DOM 就绪后的渲染入口。
   关联：依赖 sidebar-data-20261110.js 与 sidebar-render-20261110.js。
   ============================================================ */
(function () {
  'use strict';

  var SETS = window.SidebarData.SETS;
  var render = window.SidebarRender.render;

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
    var setKey = host.getAttribute('data-sidebar');
    var cfg = SETS[setKey];
    if (!cfg) return;

    /**
     * 先取站点形态再渲染菜单。
     *
     * 为什么必须先取：自用模式下要隐藏钱包/用量/注册入口。若先渲染再删，
     * 用户会看到菜单闪一下再消失（像加载失败），而且「刚出现过又没了」
     * 本身比从来没出现过更露端倪。
     *
     * 失败时按「非自用」处理直接渲染：菜单可见性只是体验层，真正的
     * 权限与存在性由服务端 404 兜底，不能因为一次 fetch 失败就让整站没菜单。
     */
    var done = false;
    var renderWith = function (selfUse) {
      if (done) return;
      done = true;
      var finalCfg = window.SidebarData.filterNav
        ? window.SidebarData.filterNav(cfg, selfUse)
        : cfg;
      render(host, finalCfg);
      initDrawer(host);
    };

    if (window.fetch) {
      var settled = false;
      var timer = setTimeout(function () { if (!settled) { settled = true; renderWith(false); } }, 800);
      fetch('/api/public.php?route=mode', { credentials: 'same-origin' })
        .then(function (r) { return r.json(); })
        .then(function (d) {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          renderWith(!!(d && d.data && d.data.self_use));
        })
        .catch(function () {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          renderWith(false);
        });
      return;
    }
    renderWith(false);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
