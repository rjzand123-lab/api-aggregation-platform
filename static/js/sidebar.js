/* 全站侧边栏 · 行为：分组折叠（含记忆与「当前页所在组自动展开」）、菜单搜索过滤、窄屏汉堡抽屉 */
(function () {
  'use strict';

  var SETS = window.SidebarData.SETS;
  var render = window.SidebarRender.render;
  var STORE_KEY = 'apigw-sidefold';
  var sidebarState = null;   // 当前已渲染的 {host, cfg, selfUse}，供保存后刷新复用
  var pendingLayout = null;  // 首次渲染完成前收到的保存结果，渲染时优先使用
  var resizeBound = false;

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

  /* 按保存的配置重排菜单：只认配置里出现的 href，其余项按默认分组追加在末尾。
     这样即使某页下线、配置里有脏数据，菜单也不会缺项。 */
  function applyLayout(cfg, layout) {
    var byHref = {};
    var defaultGroupOf = {};
    var defaultFoldedOf = {};
    var section = '';
    var sectionFolded = false;
    cfg.nav.forEach(function (it) {
      if (it.section) { section = it.section; sectionFolded = !!it.folded; return; }
      if (it.href) {
        byHref[it.href] = it;
        defaultGroupOf[it.href] = section;
        defaultFoldedOf[it.href] = sectionFolded;
      }
    });
    var RARE_TITLE = (window.SidebarData && window.SidebarData.RARE_TITLE) || '不常用';
    var groups = [], seen = {}, byTitle = {};
    layout.forEach(function (s) {
      var base = byHref[s.href];
      if (!base || seen[s.href]) return;
      seen[s.href] = 1;
      // 保存的「是否收进不常用」优先于默认；未保存过（旧配置）时沿用默认
      var it = (typeof s.rare === 'boolean') ? Object.assign({}, base, { rare: s.rare }) : base;
      // 旧配置可能把「不常用」存成真实分组名；它是渲染收纳区，不是分组
      var groupTitle = s.group;
      var fallback = !groupTitle || groupTitle === RARE_TITLE;
      if (fallback) groupTitle = defaultGroupOf[s.href] || '其他';
      // 同名组只建一次：先查已有，没有再新建，组顺序按首次出现
      var g = byTitle[groupTitle];
      if (!g) {
        g = { title: groupTitle, folded: fallback ? !!defaultFoldedOf[s.href] : !!s.folded, items: [] };
        byTitle[groupTitle] = g;
        groups.push(g);
      }
      g.items.push(it);
    });
    // 配置里没有的项（新上线的页面）追加到最后一个组，保证不漏
    var rest = [];
    cfg.nav.forEach(function (it) {
      if (!it.section && !seen[it.href]) rest.push(it);
    });
    if (rest.length) {
      if (!groups.length) groups.push({ title: '其他', folded: false, items: [] });
      groups[groups.length - 1].items = groups[groups.length - 1].items.concat(rest);
    }
    // 转成渲染器认识的扁平格式：{section} + 链接项
    var nav = [];
    groups.forEach(function (g) {
      nav.push(g.folded ? { section: g.title, folded: true } : { section: g.title });
      g.items.forEach(function (it) { nav.push(it); });
    });
    return Object.assign({}, cfg, { nav: nav });
  }

  /* 用当前侧栏配置重新渲染；layout 由调用方传入，保存后不必再请求一次。 */
  function paint(layout) {
    if (!sidebarState) return false;
    var host = sidebarState.host;
    var cfg = sidebarState.cfg;
    var finalCfg = window.SidebarData.filterNav
      ? window.SidebarData.filterNav(cfg, sidebarState.selfUse)
      : cfg;
    // 管理端菜单可由管理员在「菜单设置」页改分组与顺序（存 settings 表）
    if (layout && layout.length) finalCfg = applyLayout(finalCfg, layout);
    // 标了 rare 的入口最后统一收进「不常用」组；原分组归属不变，勾掉即回原分组
    if (window.SidebarData.collectRare) {
      finalCfg = Object.assign({}, finalCfg, { nav: window.SidebarData.collectRare(finalCfg.nav) });
    }
    render(host, finalCfg);
    initFold(host);
    initDrawer(host);
    return true;
  }

  /* 保存菜单后由菜单设置页调用；重复渲染不会重复绑定抽屉事件或插入汉堡按钮。 */
  function refresh(layout) {
    if (!sidebarState) {
      pendingLayout = layout || null;
      return !!(pendingLayout && document.querySelector('.sidebar[data-sidebar], aside[data-sidebar]'));
    }
    return paint(layout);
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
      var h = document.getElementById('nav-hamburger');
      if (h) h.classList.remove('is-open');
    };
    if (hamburger && !hamburger.__navBound) {
      hamburger.addEventListener('click', function () {
        var open = document.body.classList.toggle('nav-open');
        hamburger.classList.toggle('is-open', open);
      });
      hamburger.__navBound = true;
    }
    if (mask && !mask.__navBound) {
      mask.addEventListener('click', close);
      mask.__navBound = true;
    }
    if (closeBtn && !closeBtn.__navBound) {
      closeBtn.addEventListener('click', close);
      closeBtn.__navBound = true;
    }
    var nav = host.querySelector('.side-nav');
    if (nav) nav.addEventListener('click', function (e) {
      if (e.target.closest('.side-link')) close();
    });
    if (!resizeBound) {
      window.addEventListener('resize', function () {
        if (window.innerWidth > 900) close();
      });
      resizeBound = true;
    }
  }

  function boot() {
    // 必须限定到 .sidebar：body 上也有 data-sidebar，不限定会选到 body 并把菜单渲染进 body
    var host = document.querySelector('.sidebar[data-sidebar], aside[data-sidebar]');
    if (!host) return;
    var cfg = SETS[host.getAttribute('data-sidebar')];
    if (!cfg) return;

    // 先取站点形态再渲染：自用模式下要隐藏部分入口，先渲染再删会闪一下（详见 sidebar-data.js）
    var done = false;
    var renderWith = function (selfUse, layout) {
      if (done) return;
      done = true;
      sidebarState = { host: host, cfg: cfg, selfUse: selfUse };
      var useLayout = pendingLayout || layout;
      pendingLayout = null;
      paint(useLayout);
    };

    if (window.fetch) {
      var settled = false;
      // 管理端额外取一次菜单配置；用户端没有自定义菜单，跳过这个请求
      var isAdmin = host.getAttribute('data-sidebar') === 'admin';
      function useMenu(data) {
        if (!data || !data.modules) return null;
        var can = new Set(data.modules.flatMap(function (m) { return m.routes; }));
        if (can.has('worker_jobs') || can.has('alerts_list') || can.has('dashboard_metrics') || can.has('audit_ops') || can.has('config_schema')) {
          var items = cfg.nav.slice();
          var pos = items.findIndex(function (item) { return item.href === 'logs.html'; });
          items.splice(pos + 1, 0, {href:'worker.html', label:'任务与监控', icon:'logs'});
          cfg = Object.assign({}, cfg, {nav:items});
        }
        return data.layout || null;
      }
      var layoutReq = isAdmin
        ? fetch('/api/admin?route=menu_layout', { credentials: 'same-origin' })
            .then(function (r) { return r.json(); })
            .then(function (j) {
              if (j && j.data && j.data.modules) return useMenu(j.data);
              return fetch('/api/admin?route=me&modules=1', {credentials:'same-origin'})
                .then(function(r){ return r.json(); }).then(function(me){return useMenu(me.data);});
            })
            .catch(function () { return null; })
        : Promise.resolve(null);

      var timer = setTimeout(function () { if (!settled) { settled = true; renderWith(false, null); } }, 800);
      Promise.all([fetch('/api/public?route=mode', { credentials: 'same-origin' })
        .then(function (r) { return r.json(); })
        .catch(function () { return null; }), layoutReq])
        .then(function (res) {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          renderWith(!!(res[0] && res[0].data && res[0].data.self_use), res[1]);
        });
      return;
    }
    renderWith(false, null);
  }

  window.SidebarRefresh = refresh;

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
