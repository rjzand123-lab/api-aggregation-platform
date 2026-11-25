/* ============================================================
   首页交互（自用模式精简版：无价格区、无注册入口）
   ------------------------------------------------------------
   从 static/selfuse/index.html 的内联 <script> 抽出（原文件 384 行，超 200 行硬上限）。
   注意：这是自用模式的替代首页脚本，与原版 home.js 是两份独立文件，
   不要合并——自用模式要靠「文件内容本身就不同」来隐藏运营功能。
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

/* 动态数据：上游渠道 / 模型清单 */
(function () {
  var pipe = document.getElementById('pipe-ch');
  var grid = document.getElementById('model-grid');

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

  /* ② 模型清单：只展示可直接调用的模型名；多源冗余用一个极简计数点表示，
        不展示上游渠道名（渠道信息在 Hero 管道里已经表达过一次，重复反而干扰阅读） */
  function renderModels(models) {
    if (!grid) return;
    if (!models.length) { grid.innerHTML = '<div class="empty">暂未配置任何模型</div>'; return; }
    grid.innerHTML = models.map(function (m) {
      var n = (m.channels || []).length;
      var multi = n > 1;
      return '<div class="model-card' + (multi ? ' multi' : '') + '">' +
        '<span class="model-id">' + esc(m.id) + '</span>' +
        (multi ? '<span class="model-cnt" title="有 ' + n + ' 条渠道可提供，故障自动切换">' + n + '</span>' : '') +
      '</div>';
    }).join('');
    var st = document.getElementById('st-model');
    if (st) st.textContent = models.length;
  }

  fetch('/api/public.php?route=models').then(function (r) { return r.json(); }).then(function (d) {
    renderModels((d && d.data && d.data.models) || []);
  }).catch(function () {
    if (grid) grid.innerHTML = '<div class="empty">模型清单加载失败，请刷新重试</div>';
  });})();
