/* ============================================================
   全站侧边栏 · 数据表
   职责：版本号、16×16 内联 SVG 图标表、后台/用户端导航配置、路径归一化。
   关联：sidebar-render-20261110.js（消费）、sidebar-20261110.js（启动）。
   ============================================================ */
(function () {
  'use strict';

  var VERSION = 'v1.6.0';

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
    settings: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M19.1 4.9L17 7M7 17l-2.1 2.1"/></svg>',
  };

  var SETS = {
    admin: {
      brandHref: 'dashboard.html',
      brandSub: 'Admin Console',
      // 按「业务域」分组（{ section: 标题 } 为分组分隔），全部一级可见、不再藏进「更多」。
      //
      // ## 2026-12-08 重排（需求：「总觉得现在的这个分布不是很好」）
      //
      // 上一版有 15 项、4 组，问题集中在三处：
      //
      //   ① 「贡献审核」在「渠道与模型」组里 —— 它是审核**用户**提交的源，
      //      属于用户行为，与渠道配置不是一回事。移到「用户与交易」。
      //   ② 「公告」与「页面内容」各占一项，两套几乎一样的列表/编辑界面，
      //      而它们回答的是同一个问题：「你写给人看的东西在哪改」。合并成一页。
      //   ③ 「系统设置」塞了 11 组，其中四组根本不是站级开关
      //      （支付配置→订单页、额度包口径→商品页、日志保留期→日志页、
      //       内容安全→独立页）。设置页现在只剩真正的站级开关。
      //
      // 判断一项该放哪，用的是一条简单规则：**它回答的是谁的问题**。
      //   「这笔钱怎么进来的」→ 订单页（含支付配置与退款审核）
      //   「这个包卖多少、算不算用完」→ 商品页
      //   「日志占多少、留多久」→ 日志页
      //   「用户写了什么、我该不该放行」→ 内容管理 / 内容安全
      // 设置页只留「整站怎么运行」这类没有业务归属的开关。
      nav: [
        { section: '总览' },
        { href: 'dashboard.html', label: '概览', icon: 'dashboard' },

        { section: '渠道与模型' },
        { href: 'sources.html', label: 'API源', icon: 'sources' },
        { href: 'models.html', label: '模型', icon: 'tokens' },
        { href: 'prices.html', label: '费率定价', icon: 'price' },
        // 「代理设置」常被误当成「反代渠道」——两者在同一组内、名称相邻可对照
        { href: 'proxy.html', label: '代理设置', icon: 'proxy' },

        { section: '用户与交易' },
        // 「财务」已并入「用户与资金」一页（2026-11-23 需求第 3 条）：
        // 充值/赠送/流水/封顶都在用户页的「设置」弹窗里，不再单独占一个菜单项。
        { href: 'users.html', label: '用户与资金', icon: 'users' },
        // 贡献审核：用户提交自己的 API 源供本站收录，是用户行为审核，
        // 与「用户与资金」同组（2026-12-08 从「渠道与模型」移来）
        { href: 'contrib.html', label: '贡献审核', icon: 'users' },
        // 工单（2026-12-09）：内容安全暂停 API 后的申诉入口，属于用户行为处理
        { href: 'tickets.html', label: '工单', icon: 'logs' },
        { href: 'keys.html', label: '密钥', icon: 'keys' },
        // 商品（2026-12-03）：用户端「购买」区块的货源。放在「卡密」旁边，
        // 两者都是「用户拿钱换额度」的入口，相邻便于对照
        { href: 'products.html', label: '商品', icon: 'tokens' },
        // 订单（2026-12-08 起含支付配置与退款审核两个标签）：
        // 钱怎么进来、退不退、退多少，三件事在同一页
        { href: 'orders.html', label: '订单', icon: 'price' },
        { href: 'redeem.html', label: '卡密', icon: 'redeem' },

        { section: '内容与运营' },
        // 内容管理（2026-12-08：公告 + 页面内容合并）：两样都是「写给人看的东西」，
        // 一个临时通知、一个常驻正文，同一页两个标签
        { href: 'content.html', label: '内容管理', icon: 'logs' },
        // 内容安全（2026-12-08 从系统设置独立）：配置 + 违规记录表，
        // 记录表每天都在长，需要经常翻，不适合塞在「填一次就不动」的设置页
        { href: 'moderation.html', label: '内容安全', icon: 'settings' },

        { section: '系统' },
        { href: 'logs.html', label: '日志', icon: 'logs' },
        // 异常交叉（2026-12-11）：把「单看都正常、交叉才露馅」的行为列出来
        // （密钥跨多网段 / 账号多密钥异网段 / 同段批量注册）。
        // 放系统组是因为它是运维排查工具，不属于日常业务操作。
        { href: 'cross.html', label: '异常交叉', icon: 'logs' },
        { href: 'settings.html', label: '系统设置', icon: 'settings' }
      ]
    },
    user: {
      brandHref: '/user/index.html',
      brandSub: 'User Center',
      // 与后台一致按业务域分组：账户（看钱）→ 使用（配密钥/看用量）→ 帮助（怎么接）
      nav: [
        { section: '账户' },
        { href: '/user/index.html', label: '概览', icon: 'dashboard' },
        { href: '/user/wallet.html', label: '钱包', icon: 'wallet' },
        // 购买商品（2026-12-04）：从钱包页里的一块卡片提成独立页面。
        // 放在「钱包」正下方——两者都是「钱」的入口，相邻便于对照；
        // 而购买本身是浏览→比较→决策的完整流程，塞在钱包里
        // 夹在签到/额度包/消费统计之间，用户找不到，也不像商城。
        { href: '/user/shop.html', label: '购买商品', icon: 'price' },
        // 我的订单：支付单据（付了哪一笔、能不能续付），与钱包流水不同
        { href: '/user/orders.html', label: '我的订单', icon: 'logs' },

        { section: '使用' },
        { href: '/user/keys.html', label: '密钥管理', icon: 'keys' },
        // 请求日志（2026-11-28）：自查每个请求走了哪个源/密钥。
        // 放在「使用」组紧跟密钥管理——它回答的是「我刚才那次请求到底
        // 落到哪了」，是密钥使用过程的延伸，不是查阅型文档。
        { href: '/user/logs.html', label: '请求日志', icon: 'logs' },
        { href: '/user/sources.html', label: '我的API源', icon: 'sources' },
        { href: '/user/contrib.html', label: '我的贡献', icon: 'users' },
        // 模型价格（2026-11-27）：从文档中心挪到登录后，按账号等级显示实际单价。
        // 放在「使用」组而非「帮助」：它回答的是「我用这个模型要花多少钱」，
        // 属于日常使用决策，不是查阅型文档。
        { href: '/user/model-price.html', label: '模型价格', icon: 'price' },

        { section: '帮助' },
        // 工单（2026-12-09）：API 权限被暂停时的申诉入口，放在帮助组最前
        { href: '/user/tickets.html', label: '工单与申诉', icon: 'logs' },
        { href: '/user/guide.html', label: '接入指南', icon: 'guide' },
        { href: '/user/docs.html', label: '计费与错误码', icon: 'guide' },
        // 法律条款（2026-12-06）：放在帮助组末尾。用普通导航而非页脚，
        // 因为项目没有统一 footer，而侧栏在所有用户端页面都渲染。
        { href: '/user/terms.html', label: '用户协议', icon: 'guide' },
        { href: '/user/privacy.html', label: '隐私协议', icon: 'guide' }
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

  // 自用模式下不出现的菜单项（按 href 精确匹配）
  //
  // 与服务端 app/selfuse.go 的隐藏清单保持一致：服务端负责「访问即 404」，
  // 这里负责「菜单里看不到」。两层都做是因为——只隐藏菜单挡不住直接输 URL，
  // 只做 404 又会让菜单上留一个点了就 404 的死链接，同样露出端倪。
  //
  // 管理端菜单用的是相对 href（如 'redeem.html'），用户端是绝对路径，
  // 两种写法都要列上，否则管理端那两项过滤不掉。
  var SELFUSE_HIDDEN = [
    // 用户端（绝对路径）
    '/user/wallet.html',
    '/user/register.html',
    '/user/docs.html',
    '/user/model-price.html',
    // 管理端（相对 href）
    'prices.html',
    'redeem.html',
    // 商品（2026-12-03）：自用模式下没有「用户购买」这件事，
    // 留着会暴露本站原本对外运营
    'products.html'
  ];

  /**
   * 按站点形态过滤菜单
   * @param {object} cfg  某个 SETS 条目
   * @param {boolean} selfUse 是否自用模式
   * @returns {object} 过滤后的配置（不修改原对象）
   */
  function filterNav(cfg, selfUse) {
    if (!selfUse || !cfg || !cfg.nav) return cfg;
    var out = [];
    var pendingSection = false;
    cfg.nav.forEach(function (item) {
      // 章节标题先挂起：若该章节下所有项都被过滤掉，标题也不该留下
      if (item.section) { pendingSection = true; out.push(item); return; }
      if (SELFUSE_HIDDEN.indexOf(item.href) !== -1) return;
      if (pendingSection) {
        // 章节标题下面已经有可见项了，保留标题（它已在 out 里）
        pendingSection = false;
      }
      out.push(item);
    });
    // 清理「只剩标题、没有子项」的空章节
    var cleaned = [];
    out.forEach(function (item, i) {
      if (item.section) {
        // 看后面到下一个 section 之间是否有非 section 项
        var hasChild = false;
        for (var j = i + 1; j < out.length; j++) {
          if (out[j].section) break;
          hasChild = true; break;
        }
        if (hasChild) cleaned.push(item);
        return;
      }
      cleaned.push(item);
    });
    return Object.assign({}, cfg, { nav: cleaned });
  }

  window.SidebarData = {
    VERSION: VERSION,
    ICONS: ICONS,
    SETS: SETS,
    BRAND_SVG: BRAND_SVG,
    norm: norm,
    SELFUSE_HIDDEN: SELFUSE_HIDDEN,
    filterNav: filterNav
  };
})();
