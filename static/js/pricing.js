/* ============================================================
   定价页交互（价格表渲染 / 峰谷时段提示 / FAQ 折叠）
   ------------------------------------------------------------
   从 pricing.html 的内联 <script> 抽出（原文件 324 行，超 200 行硬上限）。
   ============================================================ */
'use strict';

/* 主题切换（与首页同一套 localStorage 键，切换后两个页面保持一致） */
(function () {
  var btn = document.getElementById('theme-toggle');
  if (!btn) return;
  var sync = function () {
    var light = document.documentElement.getAttribute('data-theme') === 'light';
    btn.setAttribute('aria-pressed', light ? 'true' : 'false');
  };
  sync();
  btn.addEventListener('click', function () {
    var light = document.documentElement.getAttribute('data-theme') === 'light';
    if (light) document.documentElement.removeAttribute('data-theme');
    else document.documentElement.setAttribute('data-theme', 'light');
    try { localStorage.setItem('apigw-theme', light ? 'dark' : 'light'); } catch (e) {}
    sync();
  });
})();

/* 域名占位符替换：把「https://你的域名」换成当前站点（FAQ 里有这类说明） */
(function () {
  var proto = location.protocol + '//' + location.host;
  var walk = function (node) {
    for (var i = 0; i < node.childNodes.length; i++) {
      var n = node.childNodes[i];
      if (n.nodeType === 3) {
        n.nodeValue = n.nodeValue.split('https://你的域名').join(proto).split('你的域名').join(location.host);
      } else if (n.nodeType === 1) { walk(n); }
    }
  };
  walk(document.body);
})();

/* 模型与价格数据（与本页同源接口，与首页一致） */
(function () {
  var esc = function (s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  };

  function fmt(v) {
    if (v === null || v === undefined) return '—';
    var n = +v;
    if (n === 0) return '免费';
    if (n < 0.0001) return n.toFixed(6);
    if (n < 0.01) return n.toFixed(4);
    if (n < 1) return n.toFixed(3).replace(/\.?0+$/, '');
    if (n < 100) return n.toFixed(2).replace(/\.?0+$/, '');
    return n.toFixed(2);
  }

  function renderModels(models) {
    var grid = document.getElementById('model-grid');
    if (!grid) return;
    if (!models || !models.length) { grid.innerHTML = '<div class="empty">暂无可用模型</div>'; return; }
    grid.innerHTML = models.map(function (m) {
      // 渠道数取自 channels 数组长度（接口只返回 id/aliases/channels，
      // 没有 source_n 字段——用错字段名会让多源标记永远不显示）
      var n = (m.channels || []).length;
      var multi = n > 1;
      return '<div class="model-card' + (multi ? ' multi' : '') + '">' +
        '<span class="model-id">' + esc(m.id) + '</span>' +
        (multi ? '<span class="model-cnt" title="有 ' + n + ' 条渠道可提供，故障自动切换">' + n + '</span>' : '') +
      '</div>';
    }).join('');
  }

  function renderPrices(prices) {
    var tb = document.getElementById('price-rows');
    if (!tb) return;
    if (!prices || !prices.length) {
      tb.innerHTML = '<tr><td colspan="4" class="loading">暂无价目</td></tr>';
      return;
    }
    tb.innerHTML = prices.map(function (p) {
      var hasPeak = p.input_offpeak !== null && p.input_offpeak !== undefined;
      var cell = function (peak, off) {
        if (!hasPeak) return '<td class="num">' + fmt(peak) + '</td>';
        var isFree = +off === 0;
        return '<td class="num">' +
          '<span class="p-hi">' + fmt(peak) + '</span>' +
          '<span class="p-lo' + (isFree ? ' free' : '') + '">' + fmt(off) + '</span>' +
        '</td>';
      };
      return '<tr>' +
        '<td><span class="model-name">' + esc(p.model) + '</span>' +
          (hasPeak ? '<span class="price-tag">峰谷</span>' : '') + '</td>' +
        cell(p.input, p.input_offpeak) +
        cell(p.cached, p.cached_offpeak) +
        cell(p.output, p.output_offpeak) +
      '</tr>';
    }).join('');
  }

  fetch('/api/public.php?route=models').then(function (r) { return r.json(); }).then(function (d) {
    renderModels((d && d.data && d.data.models) || []);
  }).catch(function () {
    var g = document.getElementById('model-grid');
    if (g) g.innerHTML = '<div class="empty">模型清单加载失败，请刷新重试</div>';
  });

  fetch('/api/public.php?route=prices').then(function (r) { return r.json(); }).then(function (d) {
    renderPrices((d && d.data && d.data.prices) || []);
  }).catch(function () {
    var tb = document.getElementById('price-rows');
    if (tb) tb.innerHTML = '<tr><td colspan="4" class="loading">价格加载失败，请刷新重试</td></tr>';
  });
})();
