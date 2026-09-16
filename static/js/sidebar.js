/*!
 * sidebar.js — 全站侧边栏（左侧导航）公共渲染器
 * 各 HTML 页面仅需留占位：<aside class="sidebar" data-sidebar="admin|user"></aside>
 * active 高亮按 location.pathname 自动判定，无需每页手写。
 */
(function () {
  'use strict';

  var VERSION = 'v1.2.0';

  /* 导航图标（16×16 内联 SVG，纯线条，无外链） */
  var ICONS = {
    dashboard: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="8" height="8" rx="1.5"/><rect x="13" y="3" width="8" height="4" rx="1.5"/><rect x="13" y="10" width="8" height="11" rx="1.5"/><rect x="3" y="14" width="8" height="7" rx="1.5"/></svg>',
    sources: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="18" height="5" rx="1.5"/><rect x="3" y="10.5" width="18" height="5" rx="1.5"/><rect x="3" y="18" width="18" height="3" rx="1.5"/></svg>',
    keys: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="9" cy="12" r="3.5"/><path d="M11.5 12l5.5 5.5"/><path d="M15 15l2 2"/></svg>',
    users: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="10" cy="8" r="3.5"/><path d="M4 21v-1a5 5 0 015-5h2a5 5 0 015 5v1"/></svg>',
    logs: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="2" width="16" height="20" rx="2"/><path d="M8 7h8M8 12h8M8 17h5"/></svg>',
    proxy: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M12 2v4M12 18v4M2 12h4M18 12h4M5 5l2.5 2.5M16.5 16.5L19 19M19 5l-2.5 2.5M7.5 16.5L5 19"/></svg>',
    tokens: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="10" width="4" height="10" rx="1"/><rect x="10" y="6" width="4" height="14" rx="1"/><rect x="16" y="2" width="4" height="18" rx="1"/></svg>',
    guide: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4.5A1.5 1.5 0 015.5 3H11v16H5.5A1.5 1.5 0 004 20.5z"/><path d="M20 4.5A1.5 1.5 0 0018.5 3H13v16h5.5a1.5 1.5 0 011.5-1.5z"/></svg>',
    wallet: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="6" width="18" height="13" rx="2.5"/><path d="M3 10.5h18"/><circle cx="17" cy="15" r="1.3"/></svg>',
    price: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M20.6 12.6l-8 8a2 2 0 01-2.8 0l-6.4-6.4a2 2 0 01-.6-1.4V4.6A1.6 1.6 0 014.4 3h8.2a2 2 0 011.4.6l6.6 6.6a2 2 0 010 2.4z"/><circle cx="8.2" cy="8.2" r="1.4"/></svg>',
    redeem: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M4 8.5A1.5 1.5 0 015.5 7h13A1.5 1.5 0 0120 8.5v1.8a2.2 2.2 0 000 3.4v1.8a1.5 1.5 0 01-1.5 1.5h-13A1.5 1.5 0 014 15.5v-1.8a2.2 2.2 0 000-3.4z"/><path d="M14 7v10"/></svg>',
    settings: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M19.1 4.9L17 7M7 17l-2.1 2.1"/></svg>'
  };

  var SETS = {
    admin: {
      brandHref: 'dashboard.html',
      brandSub: 'Admin Console',
      nav: [
        { href: 'dashboard.html', label: '概览', icon: 'dashboard' },
        { href: 'sources.html', label: 'API源', icon: 'sources' },
        { href: 'keys.html', label: '密钥', icon: 'keys' },
        { href: 'users.html', label: '用户', icon: 'users' },
        { href: 'billing.html', label: '财务', icon: 'wallet' },
        { href: 'prices.html', label: '费率', icon: 'price' },
        { href: 'redeem.html', label: '卡密', icon: 'redeem' },
        { href: 'logs.html', label: '日志', icon: 'logs' },
        { href: 'proxy.html', label: '代理设置', icon: 'proxy' },
        { href: 'settings.html', label: '系统设置', icon: 'settings' }
      ]
    },
    user: {
      brandHref: '/user/index.html',
      brandSub: 'User Center',
      nav: [
        { href: '/user/index.html', label: '概览', icon: 'dashboard' },
        { href: '/user/wallet.html', label: '钱包', icon: 'wallet' },
        { href: '/user/tokens.html', label: 'Token 用量', icon: 'tokens' },
        { href: '/user/keys.html', label: '密钥管理', icon: 'keys' },
        { href: '/user/sources.html', label: '我的API源', icon: 'sources' },
        { href: '/user/guide.html', label: '接入指南', icon: 'guide' }
      ]
    }
  };

  var BRAND_SVG =
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">' +
    '<path d="M4 6h10M4 12h16M4 18h7"/><circle cx="17" cy="6" r="2.2"/><circle cx="21" cy="12" r="2.2"/><circle cx="13" cy="18" r="2.2"/>' +
    '</svg>';

  function norm(p) {
    return (p || '').replace(/index\.html$/i, '').replace(/\/+$/, '');
  }

  function render(host, cfg) {
    var here = norm(location.pathname);
    var links = cfg.nav.map(function (item) {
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

  function boot() {
    var host = document.querySelector('[data-sidebar]');
    if (!host) return;
    var cfg = SETS[host.getAttribute('data-sidebar')];
    if (!cfg) return;
    render(host, cfg);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();