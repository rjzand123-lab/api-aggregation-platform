/* ============================================================
   公开页 · 日夜主题 + 多配色切换（首页 / 文档中心 / 自用版共用）
   ------------------------------------------------------------
   为什么抽成公共模块：这段逻辑原本在 home.js 与 pricing.js 里各有一份，
   两份**已经漂移**了——home.js 会写入图标 innerHTML，pricing.js 只设
   aria-pressed 从不写图标，于是文档中心的切换按钮是个空白方块
   （用户反馈「日夜切换按钮图标不显示」）。

   根因不是 CSS，而是「同一件事写了两遍、其中一遍漏了一半」。
   收口成一份后，两页不可能再出现图标不一致。

   约定（与 site-header.js 配套）：
     site-header.js 只输出一个空 <button id="theme-toggle">，
     图标由本模块按当前主题注入——图标含义是「点它会切到哪」：
       当前夜间 → 显示太阳（点了变日间）
       当前日间 → 显示月亮（点了变夜间）

   默认主题是**浅色**：没存过选择时 <head> 内联脚本已把 data-theme 设为 light，
   所以首次访问图标是月亮（表示点了变夜间）。本模块只负责回放/写盘与交互。

   依赖：无
   ============================================================ */
'use strict';

const ThemeToggle = (() => {

  const ICONS = {
    sun: '<svg viewBox="0 0 24 24" aria-hidden="true">' +
      '<circle cx="12" cy="12" r="4"/>' +
      '<path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>',
    moon: '<svg viewBox="0 0 24 24" aria-hidden="true">' +
      '<path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8z"/></svg>'
  };

  // 三色水滴：调色板入口。用「水滴 + 三点」而不是文字，是为了在 28px 的顶栏按钮里
  // 与主题按钮同尺寸，不撑高顶栏、不抢主 CTA 的视觉重量。
  const PALETTE_ICON = '<svg viewBox="0 0 24 24" aria-hidden="true">' +
    '<circle cx="8" cy="9" r="3.2"/><circle cx="16" cy="9" r="3.2"/><circle cx="12" cy="16" r="3.2"/></svg>';

  const KEY = 'apigw-theme';
  const PKEY = 'apigw-palette';
  const PALETTES = [
    { id: 'rose', name: '樱粉', dot: '#e8567a' },
    { id: 'blue', name: '晴蓝', dot: '#5b8fd8' },
    { id: 'green', name: '青绿', dot: '#45a37f' }
  ];

  function isLight() {
    return document.documentElement.getAttribute('data-theme') === 'light';
  }

  /** 当前配色：无值/非法值一律回落到默认 rose（与内联脚本的回放逻辑一致） */
  function getPalette() {
    const v = document.documentElement.getAttribute('data-palette');
    return PALETTES.some(p => p.id === v) ? v : 'rose';
  }

  /** 切换配色并持久化；非法名字直接忽略（防止控制台手滑写坏属性导致整套变量失效） */
  function setPalette(name) {
    if (!PALETTES.some(p => p.id === name)) return getPalette();
    document.documentElement.setAttribute('data-palette', name);
    try { localStorage.setItem(PKEY, name); } catch (e) {}
    syncPaletteBtn();
    return name;
  }

  let paletteBtn = null, pop = null;

  function syncPaletteBtn() {
    if (!pop) return;
    const cur = getPalette();
    pop.querySelectorAll('button').forEach(b => {
      b.setAttribute('aria-pressed', b.getAttribute('data-p') === cur ? 'true' : 'false');
    });
    // 配色只覆盖浅色块（深色只有一套），深色下这个入口点了没有任何效果，
    // 所以隐藏而不是留个「点了没反应」的按钮——无效控件比没有控件更让人困惑。
    if (paletteBtn) paletteBtn.style.display = isLight() ? '' : 'none';
    if (!isLight()) pop.classList.remove('open');
  }

  /** 调色板入口：挂在主题按钮右侧（同一个 .top-cta 容器里）。
      选这个位置是因为它紧挨已经存在的主题按钮——用户找「外观」时目光本来就在那儿，
      不需要新增一栏、不挤占主 CTA，也不打扰页面上任何内容。 */
  function mountPalette(themeBtn) {
    if (!themeBtn || document.getElementById('palette-toggle')) return;
    const wrap = document.createElement('span');
    wrap.className = 'palette-wrap';
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.id = 'palette-toggle';
    btn.className = 'palette-toggle palette-toggle-home';
    btn.innerHTML = PALETTE_ICON;
    btn.setAttribute('aria-label', '选择配色');
    btn.title = '选择配色';
    btn.setAttribute('aria-expanded', 'false');

    pop = document.createElement('div');
    pop.className = 'palette-pop';
    pop.setAttribute('role', 'group');
    pop.setAttribute('aria-label', '配色方案');
    PALETTES.forEach(p => {
      const b = document.createElement('button');
      b.type = 'button';
      b.setAttribute('data-p', p.id);
      b.style.background = p.dot;
      b.setAttribute('aria-label', p.name);
      b.title = p.name;
      b.addEventListener('click', () => { setPalette(p.id); pop.classList.remove('open'); btn.setAttribute('aria-expanded', 'false'); });
      pop.appendChild(b);
    });

    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const open = pop.classList.toggle('open');
      btn.setAttribute('aria-expanded', open ? 'true' : 'false');
    });
    // 点空白处收起：弹层是浮层，不收起会一直压住顶栏右侧
    document.addEventListener('click', () => { pop.classList.remove('open'); btn.setAttribute('aria-expanded', 'false'); });

    wrap.appendChild(btn);
    wrap.appendChild(pop);
    themeBtn.parentNode.insertBefore(wrap, themeBtn.nextSibling);
    paletteBtn = btn;
    syncPaletteBtn();
  }

  /** 初始化：填充图标并绑定点击。没有该按钮的页面静默跳过。 */
  function init(btnID) {
    const btn = document.getElementById(btnID || 'theme-toggle');
    if (!btn) return;

    const sync = () => {
      const light = isLight();
      // 图标表示「点击后的结果」：日间时显示月亮
      btn.innerHTML = light ? ICONS.moon : ICONS.sun;
      btn.setAttribute('aria-pressed', light ? 'true' : 'false');
      const label = light ? '切换到夜间模式' : '切换到日间模式';
      btn.setAttribute('aria-label', label);
      btn.setAttribute('title', label);
      syncPaletteBtn();
    };

    sync();
    mountPalette(btn);
    btn.addEventListener('click', () => {
      const light = isLight();
      // 显式写 dark 而不是删属性：默认已改成浅色，删属性会回到 :root 深色，
      // 两者当前等价，但显式值让「用户选过夜间」这件事在 DOM 上可读、也方便以后加深色变体。
      document.documentElement.setAttribute('data-theme', light ? 'dark' : 'light');
      try { localStorage.setItem(KEY, light ? 'dark' : 'light'); } catch (e) {}
      sync();
    });
  }

  return { init, setPalette, getPalette };
})();
