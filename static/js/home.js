/* ============================================================
   首页交互（数据条统计 / 模型清单 / 快速开始复制 / 主题切换）
   ------------------------------------------------------------
   从 index.html 的内联 <script> 抽出（原文件 359 行，超 200 行硬上限）。
   ============================================================ */
'use strict';

/* 指引地址自动识别：把「https://你的域名」替换为当前协议+域名（含代码块） */
(function () {
  var proto = location.protocol + '//' + location.host;
  var walk = function (node) {
    var i, child = node.childNodes;
    for (i = 0; i < child.length; i++) {
      var n = child[i];
      if (n.nodeType === 3) {
        n.nodeValue = n.nodeValue
          .split('https://你的域名').join(proto)
          .split('你的域名').join(location.host);
      } else if (n.nodeType === 1) {
        walk(n);
      }
    }
  };
  walk(document.body);
})();

/* 接口地址：自动识别协议头 + 域名/IP（含端口），一键复制 */
(function () {
  var base = location.protocol + '//' + location.host + '/v1';
  var urlEl = document.getElementById('api-base');
  var btn = document.getElementById('api-copy');
  if (urlEl) { urlEl.textContent = base; }
  if (!btn) { return; }
  var flash = function () {
    btn.textContent = '已复制';
    setTimeout(function () { btn.textContent = '复制'; }, 1500);
  };
  btn.addEventListener('click', function () {
    var legacy = function () {
      var t = document.createElement('textarea');
      t.value = base;
      t.style.position = 'fixed'; t.style.opacity = '0';
      document.body.appendChild(t);
      t.select();
      try { document.execCommand('copy'); } catch (e) {}
      t.remove();
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(base).then(flash, function () { legacy(); flash(); });
    } else { legacy(); flash(); }
  });
})();

/* 日间/夜间主题切换（与后台共用 localStorage 键） */
(function () {
  var KEY = 'apigw-theme';
  var ICONS = {
    dark: '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>',
    light: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8z"/></svg>'
  };
  var btn = document.getElementById('theme-toggle');
  var cur = document.documentElement.getAttribute('data-theme') === 'light' ? 'light' : 'dark';
  function apply(t) {
    cur = t;
    document.documentElement.setAttribute('data-theme', t);
    try { localStorage.setItem(KEY, t); } catch (e) {}
    if (btn) {
      btn.innerHTML = t === 'dark' ? ICONS.light : ICONS.dark;
      btn.setAttribute('aria-label', t === 'dark' ? '切换到日间模式' : '切换到夜间模式');
    }
  }
  if (btn) {
    apply(cur);
    btn.addEventListener('click', function () { apply(cur === 'dark' ? 'light' : 'dark'); });
  }
})();

/* 动态数据：上游渠道 / 模型清单 / 价格表 */
(function () {
  var pipe = document.getElementById('pipe-ch');

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }
  /* ① 上游渠道管道（Hero 右侧，最多 5 条） */
  function renderPipe(list) {
    if (!pipe) return;
    pipe.innerHTML = list.length ? list.slice(0, 5).map(function (s) {
      var model = (s.models || [])[0] || '';
      var b = (Math.min(Math.max(+s.tier || 0, 0), 2)) + 1;
      return '<div class="ch"><span class="ch-name">' + esc(s.name) + '</span>' +
        '<span class="ch-bar"><i class="b' + b + '"></i></span>' +
        '<span class="ch-num">' + esc(model) + '</span></div>';
    }).join('') : '<div class="ch"><span class="ch-name">暂无配置</span><span class="ch-bar"></span></div>';
  }

  /* ② 模型计数：首页只保留数据条里的数字，完整模型清单在 /pricing.html#models。
        原先这里还渲染 model-grid 网格，内容搬到独立页后网格已从首页移除，
        因此**不能再用 grid 作为提前返回条件**——否则 st-model 会永远是「—」，
        数据条上「可用模型」一直空着（实测过的坑）。 */
  function renderModels(models) {
    var st = document.getElementById('st-model');
    if (st) st.textContent = models.length;
  }

  /* ③ 价格表 */
  function fmt(v) {
    if (v === null || v === undefined) return '—';
    var n = +v;
    if (n === 0) return '免费';
    // 口径为「元 / 每百万 token」：常见值 0.02 ~ 60，按量级保留有效位并去掉多余的 0
    if (n < 0.0001) return n.toFixed(6);
    if (n < 0.01) return n.toFixed(4);
    if (n < 1) return n.toFixed(3).replace(/\.?0+$/, '');
    if (n < 100) return n.toFixed(2).replace(/\.?0+$/, '');
    return n.toFixed(2);
  }
  fetch('/api/public.php?route=sources').then(function (r) { return r.json(); }).then(function (d) {
    var list = (d && d.data && d.data.sources) || [];
    renderPipe(list);
    var st = document.getElementById('st-src');
    if (st) st.textContent = list.length;
  }).catch(function () {
    if (pipe) pipe.innerHTML = '<div class="ch"><span class="ch-name">加载失败</span><span class="ch-bar"></span></div>';
  });

  /**
   * 自用模式：整段移除价格区与相关导航/CTA。
   *
   * 用「移除 DOM」而不是「CSS 隐藏」：隐藏的元素仍在源码与 DOM 里，
   * 打开开发者工具一眼就能看到「这里原本有个价格表」，等于没藏。
   * 移除后页面结构与一个从未提供过计费信息的站点完全一致。
   *
   * 同时摘掉导航里的「价格」锚点与首屏 CTA 的「查看价格」按钮——
   * 否则留下点了不动的死链接，同样露端倪。
   */
  function hidePricingForSelfUse() {
    var sec = document.getElementById('pricing');
    if (sec) sec.remove();
    var navs = document.querySelectorAll('.top-nav a.navlink');
    Array.prototype.forEach.call(navs, function (a) {
      if ((a.getAttribute('href') || '') === '#pricing') a.remove();
    });
    var ctas = document.querySelectorAll('.top-cta a');
    Array.prototype.forEach.call(ctas, function (a) {
      if ((a.getAttribute('href') || '') === '#pricing') a.remove();
    });
  }

  fetch('/api/public.php?route=mode').then(function (r) { return r.json(); }).then(function (d) {
    var selfUse = !!(d && d.data && d.data.self_use);
    if (!selfUse) return;
    hidePricingForSelfUse();
  }).catch(function () {
    // 取不到形态就按公开站渲染（价格接口本身在自用模式下会 404，
    // 那时价格表会显示「加载失败」，但正常情况走不到这里）
  });

  fetch('/api/public.php?route=models').then(function (r) { return r.json(); }).then(function (d) {
    renderModels((d && d.data && d.data.models) || []);
  }).catch(function () {
    if (grid) grid.innerHTML = '<div class="empty">模型清单加载失败，请刷新重试</div>';
  });

})();
