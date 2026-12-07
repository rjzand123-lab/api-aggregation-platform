/* ============================================================
   首页交互（接口地址复制 / 主题切换 / 渠道面板 / 数据条）
   ------------------------------------------------------------
   与旧版的差异（首页重构）：
     · 价格表、模型清单、FAQ 已全部搬到 /pricing.html（文档中心），
       首页只保留「渠道面板 + 两个数字」，因此这里的 renderPrices
       与模型网格渲染整段删除——留着就是死代码。
     · 顺带修掉一个真 bug：旧代码在 models 请求失败时引用了一个
       从未定义的 grid 变量（模型网格已搬走，变量删了但 catch 没删），
       一旦该请求失败就会抛 ReferenceError，把后面的逻辑全带崩。
     · 「自用模式隐藏价格区」整段删除：价格区已不在首页，
       自用模式对 /pricing.html 的服务端 404 才是真正的拦截点
       （见 internal/app/selfuse.go 的 selfUseHiddenPages）。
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

/* 动态数据：数据条里的两个统计数字
   ------------------------------------------------------------
   Hero 右侧的「上游渠道面板」已随首页重构移除，对应的 renderPipe /
   renderPipeError / esc 一并删除——DOM 不存在了，留着就是死代码
   （而且 esc 只为那两处服务，没有别的调用方）。 */
(function () {
  // 按 id 写文本：用 base-util.js（2026-12-07 重复代码自查，原与
  // pricing.js / home-selfuse.js 各一份逐字相同的实现）
  var setNum = BaseUtil.setNum;

  /* ① 上游渠道数 */
  fetch('/api/public.php?route=sources').then(function (r) { return r.json(); }).then(function (d) {
    var list = (d && d.data && d.data.sources) || [];
    setNum('st-src', list.length);
  }).catch(function () {
    setNum('st-src', '—');
  });

  /* ② 模型数：首页只留数据条里的数字，完整清单在 /pricing.html#models。
         注意**不能用模型网格是否存在作为提前返回条件**——网格已搬走，
         那样 st-model 会永远是「—」（旧版实测踩过）。 */
  fetch('/api/public.php?route=models').then(function (r) { return r.json(); }).then(function (d) {
    setNum('st-model', ((d && d.data && d.data.models) || []).length);
  }).catch(function () {
    setNum('st-model', '—');
  });
})();
