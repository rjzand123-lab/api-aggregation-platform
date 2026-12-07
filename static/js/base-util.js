/* ============================================================
   基础工具（base-util.js）—— 不依赖任何其它脚本
   ------------------------------------------------------------
   为什么单独一个文件：HTML 转义与「按 id 写文本」这两件事，在**不加载
   common.js** 的页面上曾各自重写一遍（2026-12-07 重复代码自查）：
     · static/install.html          只加载 install.js（安装向导独立页）
     · static/selfuse/index.html    只加载 home-selfuse.js（自用版首页）
     · yqapi/index.html、yqapi/panel.html  只加载调试浮层四个脚本
     · 首页 / 定价页                只加载 home.js / pricing.js
   这些页面拿不到 App.esc，于是同一张转义表被抄了 6 遍。本文件收成一份。

   与 common.js 的关系：common.js 的 App.esc 是同一份实现，但那 30 个页面
   的加载链里没有本文件，本文件也不能反过来依赖 common.js（上面列的页面
   刻意零依赖）。两份**必须保持一致**，改转义表时两处一起改——这是
   「加载链不同」导致的最小代价，总好过 6 份各自漂移。

   用法：必须排在用到它的脚本**之前**
     <script src="/static/js/base-util.js"></script>
   ============================================================ */
'use strict';

window.BaseUtil = (() => {

  /** HTML 转义（与 common.js 的 App.esc 逐字等价） */
  function esc(s) {
    return String(s ?? '').replace(/[&<>"']/g, c => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    }[c]));
  }

  /** 按 id 写文本（元素不存在时静默跳过：数据条不是每页都有） */
  function setNum(id, val) {
    const el = document.getElementById(id);
    if (el) el.textContent = val;
  }

  return { esc, setNum };
})();
