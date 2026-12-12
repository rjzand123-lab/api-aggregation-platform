/* 全站侧边栏 · 行为：分组折叠（含记忆与「当前页所在组自动展开」）、菜单搜索过滤、窄屏汉堡抽屉 */
(function () {
  'use strict';

  var SETS = window.SidebarData.SETS;
  var render = window.SidebarRender.render;
  var STORE_KEY = 'apigw-sidefold';

  /* 折叠记忆：数组存「用户手动展开过」的组名。默认收起由数据的 folded 标记决定，
     用户手动展开/收起过一次后就以记忆为准（记忆优先于默认） */
  function loadFold() {
    try { return JSON.parse(localStorage.getItem(STORE_KEY)) || []; }
    catch (e) { return []; }
  }
  function saveFold(arr) {
    try { localStorage.setItem(STORE_KEY, JSON.stringify(arr)); } catch (e) { /* 隐私模式忽略 */ }
  }

  /* 匹配组内任一项即整组保留；无匹配的组整组隐藏 */
  function groupMatches(group, q) {
    var head = group.querySelector('.side-sec-t');
    if (head && head.textContent.indexOf(q) !== -1) return true;
    return Array.prototype.some.call(group.querySelectorAll('.side-link .side-lbl'),
      function (l) { return l.textContent.indexOf(q) !== -1; });
  }

  function applyFilter(nav, q) {
    var groups = nav.querySelectorAll('.side-group');
    var shown = 0;
    Array.prototype.forEach.call(groups, function (g) {
      var empty = q && !groupMatches(g, q);
      g.hidden = empty;
      if (empty) return;
      shown++;
      if (q) g.classList.add('force-open');
      else g.classList.remove('force-open');
    });
    // 无匹配时给一句话，而不是留一片空白（用户会以为菜单坏了）
    var tip = document.getElementById('nav-empty');
    if (tip) tip.hidden = shown > 0;
  }

  function initFold(host) {
    var nav = host.querySelector('.side-nav');
    if (!nav) return;
    var foldedList = loadFold();
    var expanded = foldedList.expanded || [];
    var hidden = foldedList.folded || [];
    var curLink = nav.querySelector('.side-link.active');
    var curGroup = curLink && curLink.closest('.side-group');

    Array.prototype.forEach.call(nav.querySelectorAll('.side-group'), function (g) {
      var head = g.querySelector('.side-section');
      var title = head ? head.querySelector('.side-sec-t').textContent : '';
      if (!head) return;
      // 用户操作过就以记忆为准；没操作过则看数据里的默认折叠标记
      var touched = hidden.indexOf(title) !== -1 || expanded.indexOf(title) !== -1;
      var foldByDefault = head.getAttribute('data-folded') === 'true';
      var shouldFold = touched ? hidden.indexOf(title) !== -1 : foldByDefault;
      // 当前页所在组永远展开，否则用户在「更多」里会看不到自己在哪
      if (g === curGroup) shouldFold = false;
      g.classList.toggle('folded', shouldFold);
      head.setAttribute('aria-expanded', shouldFold ? 'false' : 'true');
    });

    nav.addEventListener('click', function (e) {
      var head = e.target.closest('.side-section');
      if (!head) return;
      var g = head.closest('.side-group');
      var title = head.querySelector('.side-sec-t').textContent;
      var nowFolded = g.classList.toggle('folded');
      head.setAttribute('aria-expanded', nowFolded ? 'false' : 'true');
      // 两个清单互斥：展开过就记在 expanded，收起就记在 folded，后者优先
      var hi = hidden.indexOf(title), ei = expanded.indexOf(title);
      if (nowFolded) {
        if (hi === -1) hidden.push(title);
        if (ei !== -1) expanded.splice(ei, 1);
      } else {
        if (ei === -1) expanded.push(title);
        if (hi !== -1) hidden.splice(hi, 1);
      }
      saveFold({ folded: hidden, expanded: expanded });
    });

    // 搜索：输入即过滤；ESC 清空并复位
    var search = document.getElementById('nav-search');
    if (search) {
      search.addEventListener('input', function () { applyFilter(nav, search.value.trim()); });
      search.addEventListener('keydown', function (e) {
        if (e.key === 'Escape') { search.value = ''; applyFilter(nav, ''); }
      });
    }
  }

  /* 窄屏汉堡抽屉：注入顶栏汉堡按钮与遮罩；点菜单项/遮罩/✕ 关闭 */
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
    var nav = host.querySelector('.side-nav');
    if (nav) nav.addEventListener('click', function (e) {
      if (e.target.closest('.side-link')) close();
    });
    window.addEventListener('resize', function () {
      if (window.innerWidth > 900) close();
    });
  }

  function boot() {
    // 必须限定到 .sidebar：body 上也有 data-sidebar，不限定会选到 body 并把菜单渲染进 body
    var host = document.querySelector('.sidebar[data-sidebar], aside[data-sidebar]');
    if (!host) return;
    var cfg = SETS[host.getAttribute('data-sidebar')];
    if (!cfg) return;

    // 先取站点形态再渲染：自用模式下要隐藏部分入口，先渲染再删会闪一下（详见 sidebar-data.js）
    var done = false;
    var renderWith = function (selfUse) {
      if (done) return;
      done = true;
      var finalCfg = window.SidebarData.filterNav
        ? window.SidebarData.filterNav(cfg, selfUse)
        : cfg;
      render(host, finalCfg);
      initFold(host);
      initDrawer(host);
    };

    if (window.fetch) {
      var settled = false;
      var timer = setTimeout(function () { if (!settled) { settled = true; renderWith(false); } }, 800);
      fetch('/api/public?route=mode', { credentials: 'same-origin' })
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
