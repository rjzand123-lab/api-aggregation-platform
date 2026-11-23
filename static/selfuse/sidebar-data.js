/* ============================================================
   全站侧边栏 · 数据源（管理端 / 用户端菜单定义）
   职责：只放静态数据（菜单项、图标、品牌），渲染在 sidebar-render.js。
   关联：sidebar.js（启动与抽屉）、sidebar-render.js（DOM 输出）。
   ============================================================ */
(function () {
  'use strict';

  var VERSION = '20261123';

  var ICONS = {
    dashboard: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7" height="9" rx="1.5"/><rect x="14" y="3" width="7" height="5" rx="1.5"/><rect x="14" y="12" width="7" height="9" rx="1.5"/><rect x="3" y="16" width="7" height="5" rx="1.5"/></svg>',
    sources: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><ellipse cx="12" cy="5.5" rx="8" ry="3"/><path d="M4 5.5v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6"/><path d="M4 11.5v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6"/></svg>',
    keys: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="8.5" cy="11.5" r="4"/><path d="M12 15.5L19 22M15.5 18.5l2-2"/></svg>',
    users: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="9" cy="8" r="3.5"/><path d="M3 20c0-3.3 2.7-5.5 6-5.5s6 2.2 6 5.5"/><path d="M16 5.5a3 3 0 010 5.8M18 20c0-2.5-1-4.4-2.6-5.3"/></svg>',
    logs: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M5 4h11l3 3v13H5z"/><path d="M8 10h8M8 14h8M8 18h5"/></svg>',
    settings: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M19.1 4.9L17 7M7 17l-2.1 2.1"/></svg>',
    proxy: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="6" cy="6" r="2.5"/><circle cx="18" cy="6" r="2.5"/><circle cx="12" cy="18" r="2.5"/><path d="M8.5 6h7M7.2 8.2l3.6 7.6M16.8 8.2l-3.6 7.6"/></svg>',
    tokens: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="10" width="4" height="10" rx="1"/><rect x="10" y="6" width="4" height="14" rx="1"/><rect x="16" y="2" width="4" height="18" rx="1"/></svg>',
    guide: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M4 5.5A2.5 2.5 0 016.5 3H20v15H6.5A2.5 2.5 0 004 20.5z"/><path d="M4 20.5A2.5 2.5 0 016.5 18H20"/></svg>'
  };

  var SETS = {
    admin: {
      brandHref: 'dashboard.html',
      brandSub: 'Admin Console',
      nav: [
        { section: '总览' },
        { href: 'dashboard.html', label: '概览', icon: 'dashboard' },

        { section: '渠道与模型' },
        { href: 'sources.html', label: 'API源', icon: 'sources' },
        { href: 'relay.html', label: '反代渠道', icon: 'proxy' },
        { href: 'models.html', label: '模型', icon: 'tokens' },
        { href: 'proxy.html', label: '代理设置', icon: 'proxy' },

        { section: '账户' },
        { href: 'users.html', label: '用户', icon: 'users' },
        { href: 'keys.html', label: '密钥', icon: 'keys' },

        { section: '运维' },
        { href: 'logs.html', label: '日志', icon: 'logs' },
        { href: 'settings.html', label: '系统设置', icon: 'settings' }
      ]
    },
    user: {
      brandHref: '/user/index.html',
      brandSub: 'User Center',
      nav: [
        { section: '使用' },
        { href: '/user/index.html', label: '概览', icon: 'dashboard' },
        { href: '/user/keys.html', label: '密钥管理', icon: 'keys' },
        { href: '/user/sources.html', label: '我的API源', icon: 'sources' },

        { section: '帮助' },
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

  window.SidebarData = {
    VERSION: VERSION,
    ICONS: ICONS,
    SETS: SETS,
    BRAND_SVG: BRAND_SVG,
    norm: norm
  };
})();
