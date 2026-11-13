/* ============================================================
   全站侧边栏 · 渲染与「更多」分组
   职责：生成导航 DOM、active 高亮、「更多」分组内联展开/收起。
   关联：数据来自 sidebar-data-20261110.js；启动由 sidebar-20261110.js 负责。
   ============================================================ */
(function () {
  'use strict';

  var ICONS = window.SidebarData.ICONS;
  var BRAND_SVG = window.SidebarData.BRAND_SVG;
  var VERSION = window.SidebarData.VERSION;
  var norm = window.SidebarData.norm;

  function render(host, cfg) {
    var here = norm(location.pathname);
    var links = cfg.nav.map(function (item) {
      // 「更多」渲染为按钮 + 分组内联展开（运营/运维）；当前页在分组内时初始保持展开
      if (item.kind === 'more') {
        var openNow = moreActive(cfg, here);
        return '<div class="more-wrap' + (openNow ? ' open' : '') + '">' +
          '<button type="button" class="side-link more-btn" data-more="1" aria-haspopup="menu" aria-expanded="' + (openNow ? 'true' : 'false') + '">' +
          '<span class="side-ico">' + (ICONS[item.icon] || '') + '</span>' +
          '<span class="side-lbl">' + item.label + '</span></button>' +
          buildMoreDrop(cfg) +
          '</div>';
      }
      // 相对 href 按当前页面目录解析，后台目录名可任意修改（active 高亮不受影响）
      var target = new URL(item.href, location.href).pathname;
      var active = norm(target) === here || location.pathname === target;
      var icoHtml = ICONS[item.icon] || '';
      return '<a href="' + item.href + '" class="side-link' + (active ? ' active' : '') + '">' +
        '<span class="side-ico">' + icoHtml + '</span>' +
        '<span class="side-lbl">' + item.label + '</span></a>';
    }).join('\n      ');

    host.classList.add('sidebar');
    host.innerHTML =
      '<button class="drawer-close" id="nav-close" type="button" aria-label="关闭菜单">×</button>' +
      '<a class="brand" href="' + cfg.brandHref + '">' +
        '<span class="brand-mark" aria-hidden="true">' + BRAND_SVG + '</span>' +
        '<span class="brand-text">API 聚合网站<small>' + cfg.brandSub + '</small></span>' +
      '</a>' +
      '<nav class="side-nav">' +
        links +
      '</nav>' +
      '<div class="sidebar-foot">' +
        '<a href="/">← 返回网站首页</a>' +
        '<span class="foot-ver">' + VERSION + '</span>' +
      '</div>';

    var moreBtn = host.querySelector('.more-btn');
    if (moreBtn) {
      // 点击按钮切换展开；点子项不收起（跳转后由 moreActive 保持展开态）
      moreBtn.addEventListener('click', function (e) { e.stopPropagation(); toggleMore(moreBtn); });
    }
  }

  /* 当前页是否位于「更多」分组内：点击子项跳转后保持展开态，不再收进去 */
  function moreActive(cfg, here) {
    var more = null;
    for (var i = 0; i < cfg.nav.length; i++) {
      if (cfg.nav[i].kind === 'more') { more = cfg.nav[i]; break; }
    }
    if (!more) return false;
    var groups = more.groups || [];
    for (var g = 0; g < groups.length; g++) {
      var items = groups[g].items || [];
      for (var j = 0; j < items.length; j++) {
        var target = new URL(items[j].href, location.href).pathname;
        if (norm(target) === here || location.pathname === target) return true;
      }
    }
    return false;
  }

  /* 「更多」分组内联展开内容：低频页面按组展示（运营/运维），当前页高亮 */
  function buildMoreDrop(cfg) {
    var more = null;
    for (var i = 0; i < cfg.nav.length; i++) {
      if (cfg.nav[i].kind === 'more') { more = cfg.nav[i]; break; }
    }
    if (!more) return '';
    var here = norm(location.pathname);
    var groupsHtml = (more.groups || []).map(function (g) {
      var items = (g.items || []).map(function (it) {
        var target = new URL(it.href, location.href).pathname;
        var active = norm(target) === here || location.pathname === target;
        return '<a href="' + it.href + '" class="more-item' + (active ? ' active' : '') + '">' +
          '<span class="more-ico">' + (ICONS[it.icon] || '') + '</span>' + it.label + '</a>';
      }).join('');
      return '<div class="more-group"><div class="more-group-title">' + g.title + '</div>' + items + '</div>';
    }).join('');
    return '<div class="more-drop" role="menu">' + groupsHtml + '</div>';
  }

  /* 下拉开关：同一时刻只展开一个；Esc / 点击面板外收起（菜单类组件允许点外部关闭） */
  function closeAllMore() {
    var all = document.querySelectorAll('.more-wrap.open');
    for (var i = 0; i < all.length; i++) {
      all[i].classList.remove('open');
      var b = all[i].querySelector('.more-btn');
      if (b) b.setAttribute('aria-expanded', 'false');
    }
  }
  function toggleMore(btn) {
    var wrap = btn.parentElement;
    var willOpen = !wrap.classList.contains('open');
    closeAllMore();
    if (willOpen) {
      wrap.classList.add('open');
      btn.setAttribute('aria-expanded', 'true');
    }
  }
  document.addEventListener('click', function (e) {
    if (e.target.closest && e.target.closest('.more-wrap')) return;
    closeAllMore();
  });
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') closeAllMore();
  });

  window.SidebarRender = {
    render: render,
    closeAllMore: closeAllMore
  };
})();
