/* ============================================================
   全站侧边栏 · 渲染
   职责：生成导航 DOM（含分组标题）、active 高亮。
   关联：数据来自 sidebar-data.js；启动由 sidebar.js 负责。

   结构：nav 数组里 { section: '标题' } 表示一个分组分隔，其余为链接项。
   分组只做视觉分隔与语义归类，不折叠、不藏二级——所有页面一级可达。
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
      // 分组标题：仅做视觉分隔，不参与高亮
      if (item.section) {
        return '<div class="side-section">' + item.section + '</div>';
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
  }

  window.SidebarRender = {
    render: render
  };
})();
