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

/* 动态数据：模型清单 + 渠道数
   ------------------------------------------------------------
   Hero 右侧的渠道面板已随首页重构移除，renderPipe / renderPipeError
   一并删除（DOM 不存在，留着是死代码）。 */
(function () {
  var grid = document.getElementById('model-grid');

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function setNum(id, val) {
    var el = document.getElementById(id);
    if (el) el.textContent = val;
  }

  /* 模型清单：只展示可直接调用的模型名；多源冗余用一个极简计数点表示，
     不展示上游渠道名（渠道信息在数据条里已经表达过一次，重复反而干扰阅读） */
  function renderModels(models) {
    if (!grid) return;
    if (!models.length) { grid.innerHTML = '<div class="empty">暂未配置任何模型</div>'; return; }
    grid.innerHTML = models.map(function (m) {
      // 接口只给 count（渠道名已从公开接口移除，见 adminextra_part3.go）
      var n = +m.count || 0;
      var multi = n > 1;
      return '<div class="model-card' + (multi ? ' multi' : '') + '">' +
        '<span class="model-id">' + esc(m.id) + '</span>' +
        (multi ? '<span class="model-cnt" title="有 ' + n + ' 条渠道可提供，故障自动切换">' + n + '</span>' : '') +
      '</div>';
    }).join('');
    setNum('st-model', models.length);
  }

  fetch('/api/public.php?route=models').then(function (r) { return r.json(); }).then(function (d) {
    renderModels((d && d.data && d.data.models) || []);
  }).catch(function () {
    if (grid) grid.innerHTML = '<div class="empty">模型清单加载失败，请刷新重试</div>';
  });

  /* 渠道数（面板已移除，只留数据条数字） */
  fetch('/api/public.php?route=sources').then(function (r) { return r.json(); }).then(function (d) {
    setNum('st-src', ((d && d.data && d.data.sources) || []).length);
  }).catch(function () {
    setNum('st-src', '—');
  });
})();
