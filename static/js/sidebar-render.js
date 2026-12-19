/* 全站侧边栏 · 渲染：把扁平导航按 { section } 切成可折叠分组，附搜索框与 active 高亮。数据见 sidebar-data.js，行为见 sidebar.js */
(function () {
  'use strict';

  var ICONS = window.SidebarData.ICONS;
  var BRAND_SVG = window.SidebarData.BRAND_SVG;
  var VERSION = window.SidebarData.VERSION;
  var norm = window.SidebarData.norm;

  var CHEVRON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9l6 6 6-6"/></svg>';
  var esc = function (s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  };

  /* 按 { section } 标记把扁平数组切成组；折叠只收视觉，所有页面仍一级可达 */
  function groupNav(nav) {
    var groups = [], cur = null;
    nav.forEach(function (item) {
      if (item.section) { cur = { title: item.section, folded: !!item.folded, items: [] }; groups.push(cur); return; }
      if (!cur) { cur = { title: '', items: [] }; groups.push(cur); }
      cur.items.push(item);
    });
    return groups;
  }

  function render(host, cfg) {
    var here = norm(location.pathname);
    var html = groupNav(cfg.nav).map(function (g) {
      var items = g.items.map(function (item) {
        var target = new URL(item.href, location.href).pathname;
        var active = norm(target) === here || location.pathname === target;
        return '<a href="' + item.href + '" class="side-link' + (active ? ' active' : '') + '">' +
          '<span class="side-ico">' + (ICONS[item.icon] || '') + '</span>' +
          '<span class="side-lbl">' + item.label + '</span></a>';
      }).join('');
      // data-folded：该组默认是否收起（低频组用）；用户手动操作后以记忆为准
      var head = g.title
        ? '<button class="side-section" type="button" aria-expanded="true"' +
            (g.folded ? ' data-folded="true"' : '') + '>' +
            '<span class="side-sec-t">' + esc(g.title) + '</span>' +
            '<span class="side-chev" aria-hidden="true">' + CHEVRON + '</span>' +
          '</button>'
        : '';
      return '<section class="side-group">' + head + '<div class="side-body">' + items + '</div></section>';
    }).join('\n      ');

    host.classList.add('sidebar');
    host.innerHTML =
      '<button class="drawer-close" id="nav-close" type="button" aria-label="关闭菜单">×</button>' +
      '<a class="brand" href="' + cfg.brandHref + '">' +
        '<span class="brand-mark" aria-hidden="true">' + BRAND_SVG + '</span>' +
        '<span class="brand-text">API 聚合网站<small>' + cfg.brandSub + '</small></span>' +
      '</a>' +
      '<input class="side-search" id="nav-search" type="search" placeholder="搜索菜单…" aria-label="搜索菜单" autocomplete="off">' +
      '<nav class="side-nav">' + html + '</nav>' +
      '<p class="side-empty" id="nav-empty" hidden>没有匹配的菜单</p>' +
      '<div class="sidebar-foot">' +
        '<a href="/">← 返回网站首页</a>' +
        '<span class="foot-ver">' + VERSION + '</span>' +
      '</div>';
  }

  window.SidebarRender = { render: render, groupNav: groupNav };
})();
