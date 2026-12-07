/* ============================================================
   公共工具 · 主题与配色（日间/夜间 + 多配色，localStorage 持久化）
   ------------------------------------------------------------
   2026-12-07 从 common-theme.js 拆出（原文件 241 行 > 240 死线）。
   拆的依据是**职责**：本文件只管「用户选了什么外观、怎么回放、怎么切换」，
   而 common-theme.js 还管铃铛注入、公告加载、Api 轮询、诊断开关——
   那些是「页面外围能力」，改动的理由与外观毫无关系。

   对外契约不变：Theme 仍由 common-theme.js 组装导出，
   调用方（user-notice-bell.js 的 Theme.waitApi）无需改动。

   - 夜间：近黑蓝 + 信号琥珀（html[data-theme="dark"]）
   - 日间（默认）：樱花粉（html[data-theme="light"]）
   - 多配色：html[data-palette] = rose|blue|green，只覆盖浅色块
   防闪烁：各页面 <head> 内联脚本先行写入 data-theme / data-palette，
   本模块负责按钮注入、点击切换与回放写盘。
   ============================================================ */
'use strict';

const ThemeSkin = (() => {
  const KEY = 'apigw-theme';
  const LIGHT = 'light', DARK = 'dark';
  const ICONS = {
    [DARK]: '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>',
    [LIGHT]: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8z"/></svg>'
  };

  /* 调色板数据必须与 theme-toggle.js（公开页那套）完全一致：同 key、同 id、同 dot 色值。
     没抽公共文件的原因见本文件尾「多配色的来源」注释。 */
  const PKEY = 'apigw-palette';
  const PALETTES = [{ id: 'rose', name: '樱粉', dot: '#e8567a' }, { id: 'blue', name: '晴蓝', dot: '#5b8fd8' }, { id: 'green', name: '青绿', dot: '#45a37f' }];
  const PALETTE_ICON = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="8" cy="9" r="3.2"/><circle cx="16" cy="9" r="3.2"/><circle cx="12" cy="16" r="3.2"/></svg>';

  /** 读取用户上次选择。兜底刻意保持「无属性即深色」——与 CSS 的 :root 深色一致；
      默认浅色由 <head> 内联脚本保证（它一定先于本文件把属性设成 light）。 */
  function current() {
    return document.documentElement.getAttribute('data-theme') === LIGHT ? LIGHT : DARK;
  }

  /** 当前配色：无值/非法值一律回落 rose（与 <head> 内联脚本的回放逻辑一致） */
  function getPalette() {
    const v = document.documentElement.getAttribute('data-palette');
    return PALETTES.some(p => p.id === v) ? v : 'rose';
  }

  /** 切换配色并写盘；非法名字直接忽略（防止手滑写坏属性导致整套变量失效） */
  function setPalette(name) {
    if (!PALETTES.some(p => p.id === name)) return getPalette();
    document.documentElement.setAttribute('data-palette', name);
    try { localStorage.setItem(PKEY, name); } catch (e) { /* 隐私模式忽略 */ }
    syncPaletteBtn();
    return name;
  }

  let paletteBtn = null, pop = null;

  /** 同步选中态与可见性：深色下隐藏（配色只覆盖浅色块，点了没有效果） */
  function syncPaletteBtn() {
    if (!pop) return;
    const cur = getPalette(), light = current() === LIGHT;
    pop.querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed', b.getAttribute('data-p') === cur ? 'true' : 'false'));
    if (paletteBtn) paletteBtn.style.display = light ? '' : 'none';
    if (!light) pop.classList.remove('open');
  }

  /** 注入调色板入口。DOM 必须与 theme-toggle.js 一致（palette-wrap > palette-toggle + palette-pop），
      否则无法共用同一份 .palette-* CSS。 */
  function mountPalette(themeBtn) {
    if (!themeBtn || document.getElementById('palette-toggle')) return;
    const wrap = document.createElement('span');
    // 登录页主题按钮是 fixed（.theme-toggle-fixed），调色板必须同款，否则会掉进登录框的普通流里
    const fixed = themeBtn.classList.contains('theme-toggle-fixed');
    wrap.className = 'palette-wrap' + (fixed ? ' palette-wrap-fixed' : '');
    const btn = document.createElement('button');
    btn.type = 'button'; btn.id = 'palette-toggle'; btn.className = 'palette-toggle';
    btn.innerHTML = PALETTE_ICON; btn.title = '选择配色'; btn.setAttribute('aria-label', '选择配色');
    btn.setAttribute('aria-expanded', 'false');
    pop = document.createElement('div');
    pop.className = 'palette-pop';
    pop.setAttribute('role', 'group'); pop.setAttribute('aria-label', '配色方案');
    pop.innerHTML = PALETTES.map(p => '<button type="button" data-p="' + p.id + '" style="background:' + p.dot +
      '" aria-label="' + p.name + '" title="' + p.name + '"></button>').join('');
    // 事件委托：三个圆点共用一个处理函数，免去逐点绑定
    pop.onclick = (e) => {
      const dot = e.target.closest('button');
      if (!dot) return;
      setPalette(dot.getAttribute('data-p'));
      pop.classList.remove('open'); btn.setAttribute('aria-expanded', 'false');
    };
    btn.onclick = (e) => {
      e.stopPropagation();
      const open = pop.classList.toggle('open');
      btn.setAttribute('aria-expanded', open ? 'true' : 'false');
    };
    // 点空白处收起：浮层不收起会一直压住顶栏右侧
    document.addEventListener('click', () => { pop.classList.remove('open'); btn.setAttribute('aria-expanded', 'false'); });
    wrap.appendChild(btn); wrap.appendChild(pop);
    themeBtn.parentNode.insertBefore(wrap, themeBtn.nextSibling);
    paletteBtn = btn;
    syncPaletteBtn();
  }

  function apply(theme) {
    document.documentElement.setAttribute('data-theme', theme);
    try { localStorage.setItem(KEY, theme); } catch (e) { /* 隐私模式忽略 */ }
    const btn = document.getElementById('theme-toggle');
    // 图标 = 点击后可切换到的目标主题
    if (btn) btn.innerHTML = theme === DARK ? ICONS[LIGHT] : ICONS[DARK];
    syncPaletteBtn();
  }

  const toggle = () => apply(current() === DARK ? LIGHT : DARK);

  /** 恢复上次选择（没存过默认浅色），并注入主题/配色按钮 */
  function boot() {
    // 与 <head> 内联脚本一致：恢复用户选择；没存过则默认浅色
    let saved = null;
    try { saved = localStorage.getItem(KEY); } catch (e) {}
    if (saved === LIGHT || saved === DARK) apply(saved);
    else apply(LIGHT);

    // 注入切换按钮：优先 maintop-right，其次登录页（固定右上角）
    const host = document.querySelector('.maintop-right') || document.querySelector('.login-wrap');
    if (!host || document.getElementById('theme-toggle')) return;
    const btn = document.createElement('button');
    btn.type = 'button'; btn.id = 'theme-toggle';
    btn.className = 'theme-toggle' + (host.classList.contains('login-wrap') ? ' theme-toggle-fixed' : '');
    btn.setAttribute('aria-label', current() === DARK ? '切换到日间模式' : '切换到夜间模式');
    btn.title = '切换主题';
    btn.innerHTML = current() === DARK ? ICONS[LIGHT] : ICONS[DARK];
    btn.addEventListener('click', toggle);
    host.insertBefore(btn, host.firstChild);
    mountPalette(btn);   // 调色板紧挨主题按钮注入（外观类入口放同一处）
  }

  /* 多配色的来源：PALETTES 与 getPalette/setPalette 在 theme-toggle.js 里也有一份（未抽公共
     theme-palette.js 是因为两文件面向不同页面、加载时机不同，抽文件要连带改 3 个公开页与
     theme-toggle.js，超出范围、风险大于收益）。改配色须同步两处；.palette-* 样式亦各持一份。 */

  return { current, apply, toggle, getPalette, setPalette, boot };
})();
