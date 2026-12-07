/* ============================================================
   文档页交互（pricing.html → 文档中心）
   ------------------------------------------------------------
   职责两件：域名占位符替换、模型清单 + 概览数字。

   2026-11-27 变更：**价格表已从本页移除**（需求：「移除文档中心的模型定价，
   模型定价在用户后台登录之后显示，根据其账号等级显示」）。
   价格是「按等级不同的钱」，公开页只能给原价、用户还得自己乘倍率，
   容易引起「页面价与账单不符」的投诉。现在见 /user/model-price.html。
   本页因此不再请求 route=prices，也不再渲染价格表。
   主题切换已收口到 theme-toggle.js（原先这里与 home.js 各一份，
   且本文件的版本漏写图标 → 文档中心按钮空白）。

   为什么数据全部来自后端公开接口（/api/public.php?route=…）：
   模型清单与价格是后端费率表的投影，前端硬编码一份必然漂移
   （改了费率忘记改页面，用户看到的就是错价）。

   与旧版差异：本页已从「营销版式」改成「左目录 + 窄正文」的文档版式，
   因此元素 class 统一换成 doc-* 前缀（见 docs-content.css）。
   概览数据条（上游渠道数 / 可用模型数）也搬到本页，
   原先它在首页由 home.js 渲染。

   依赖：common.js（App.copyText 不在此用）、无其它前端模块
   ============================================================ */
'use strict';

/* ---------- ① 域名占位符替换（FAQ 里的 https://你的域名） ---------- */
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

/* ---------- ② 数据渲染 ---------- */
(function () {
  var esc = function (s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  };

  /* 价格口径为「元 / 每百万 token」：常见值 0.02 ~ 60，
     按量级保留有效位并去掉多余的 0。 */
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

  function setNum(id, val) {
    var el = document.getElementById(id);
    if (el) el.textContent = val;
  }

  /* 模型清单：药丸云。渠道数取自 count 字段——
     接口只返回 id/count（不返回渠道名与上游别名，2026-12-07 安全收敛），
     用错字段名会让多源徽标永远不显示（踩过的坑：曾经按 source_n 读）。 */
  function renderModels(models) {
    var grid = document.getElementById('model-grid');
    if (!grid) return;
    if (!models || !models.length) {
      grid.innerHTML = '<div class="doc-empty">暂无可用模型</div>';
      return;
    }
    grid.innerHTML = models.map(function (m) {
      var n = +m.count || 0;
      return '<span class="doc-model">' +
        '<span class="doc-model-id">' + esc(m.id) + '</span>' +
        (n > 1 ? '<span class="doc-model-cnt" title="有 ' + n + ' 条渠道可提供，故障自动切换">' + n + '</span>' : '') +
      '</span>';
    }).join('');
    setNum('st-model', models.length);
  }

  /* ---------- ③ 取数 ---------- */
  fetch('/api/public.php?route=models').then(function (r) { return r.json(); }).then(function (d) {
    renderModels((d && d.data && d.data.models) || []);
  }).catch(function () {
    var g = document.getElementById('model-grid');
    if (g) g.innerHTML = '<div class="doc-empty">模型清单加载失败，请刷新重试</div>';
  });

  /* 概览数据条：上游渠道数（只统计启用且非用户自有的公开源） */
  fetch('/api/public.php?route=sources').then(function (r) { return r.json(); }).then(function (d) {
    var list = (d && d.data && d.data.sources) || [];
    setNum('st-src', list.length);
  }).catch(function () {
    setNum('st-src', '—');
  });
})();
