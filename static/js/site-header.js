/* ============================================================
   公开页公共头部：背景特效 + 顶栏
   ------------------------------------------------------------
   为什么抽成 JS：首页、定价页、自用版首页三个页面各自内联了
   一整段完全相同的「背景特效 + 顶栏」结构（各约 28 行），
   既让每个 HTML 都多出一截重复代码，也让「改导航」必须同步改三处。

   抽成模块后：导航项与 CTA 按钮由各页面传参，结构只写一次。

   为什么用同步注入而不是 fetch 模板：顶栏是首屏元素，
   异步加载会导致页面先渲染出无头部的空白再跳变。
   这里在 <body> 起始处同步 document.write，浏览器解析时就已就位。

   用法（放在 <body> 之后第一行）：
     <script src="/static/js/site-header.js"></script>
     <script>SiteHeader.render({
       nav: [{href:'#usage', text:'接入方式'}, ...],
       cta: 'home' | 'pricing'
     })</script>
   ============================================================ */
'use strict';

const SiteHeader = (() => {

  // 品牌图标：三行横线 + 三个节点，示意「多源汇聚」
  const BRAND_SVG = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" ' +
    'stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">' +
    '<path d="M4 6h10M4 12h16M4 18h7"/>' +
    '<circle cx="17" cy="6" r="2.2"/><circle cx="21" cy="12" r="2.2"/><circle cx="13" cy="18" r="2.2"/>' +
    '</svg>';

  const BG_FX = `<div class="bg-fx">
  <div class="bg-grid"></div>
  <div class="bg-glow"></div>
  <div class="bg-noise"></div>
</div>`;

  /** 渲染背景特效 + 顶栏；o.nav 导航项，o.cta 'home' | 'pricing'，o.title 顶栏注释文案 */
  function render(o) {
    const opts = o || {};
    const nav = (opts.nav || []).map(n =>
      `      <a class="navlink" href="${n.href}">${n.text}</a>`).join('\n');
    const backHome = opts.cta === 'pricing'
      ? '\n      <a class="btn btn-ghost btn-sm" href="/">返回首页</a>'
      : '';
    const html = `${BG_FX}

<!-- ============ 顶栏${opts.title ? '（' + opts.title + '）' : ''} ============ -->
<header class="top">
  <div class="top-in">
    <a class="brand" href="/">
      <span class="brand-mark" aria-hidden="true">
        ${BRAND_SVG}
      </span>
      <span class="brand-name">API 聚合网站<small>Multi-Source Gateway</small></span>
    </a>
    <nav class="top-nav">
${nav}
    </nav>
    <div class="top-cta">
      <button class="theme-toggle theme-toggle-home" id="theme-toggle" aria-label="切换主题" title="切换主题"></button>${backHome}
      <a class="btn btn-primary btn-sm" id="site-header-login" href="/user/login.html">登录</a>
    </div>
  </div>
</header>`;
    document.write(html);
    syncLoginState();
  }

  // 顶栏「登录」按钮按真实会话切换：已登录显示「进入个人中心」，未登录保持「登录」。
  function syncLoginState() {
    const run = () => {
      const link = document.getElementById('site-header-login');
      if (!link || !window.fetch) return;
      fetch('/api/user?route=me', { credentials: 'same-origin' })
        .then(r => (r.ok ? r.json() : null))
        .then(j => {
          if (j && j.ok === true) {
            link.textContent = '进入个人中心';
            link.href = '/user/index.html';
          }
        })
        .catch(() => { /* 未登录或网络失败时保持默认「登录」 */ });
    };
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', run);
    } else {
      run();
    }
  }


  // 页脚：三个公开页完全相同，只有版本号需要跟随发布更新
  const FOOT_SVG = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" ' +
    'stroke-width="2" stroke-linecap="round">' +
    '<path d="M4 6h10M4 12h16M4 18h7"/>' +
    '<circle cx="17" cy="6" r="2"/><circle cx="21" cy="12" r="2"/><circle cx="13" cy="18" r="2"/>' +
    '</svg>';

  /**
   * 渲染页脚
   * @param {object} [o]
   * @param {string} [o.version] 版本号，默认 v1.7.0
   */
  function renderFooter(o) {
    const version = (o && o.version) || 'v1.7.0';
    document.write(`<footer class="foot">
  <div class="foot-in">
    <span class="f-brand">
      <span class="mark">${FOOT_SVG}</span>
      API 聚合网站 · Multi-Source Gateway
    </span>
    <span class="f-links">
      <a href="/user/guide.html">接入指南</a>
      <a href="/user/login.html">登录</a>
      <span>${version}</span>
    </span>
  </div>
</footer>`);
  }

  return { render, renderFooter };
})();
