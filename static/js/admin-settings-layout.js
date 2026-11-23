/* ============================================================
   管理后台 · 系统设置 / 页面骨架（admin-settings-layout.js）
   职责：把设置页从「一个大网格平铺 8 张卡」改成「左侧分组锚点 + 右侧分组落卡」。
   用法：admin-settings.js 组装好每组的卡片 HTML 后调用 shell(groups)，再调 mount(view)。
   降级：即使 JS 未执行（或本文件加载失败），<noscript> 之外的分组标题仍是普通标题，
        页面按纵向顺序可读——分组信息不依赖 JS。
   依赖：无（纯 DOM + IntersectionObserver，无外部库）
   ============================================================ */
'use strict';

const AdminSettingsLayout = (() => {

  /**
   * 页面骨架。
   * @param {Array<{id:string, title:string, note?:string, cards:string[]}>} groups 分组定义（顺序即展示顺序）
   * @returns {string} 设置页 body 的完整 HTML（含左导航 + 右侧分组）
   */
  function shell(groups) {
    const nav = groups.map((g, i) =>
      `<a class="settings-nav-item${i === 0 ? ' active' : ''}" href="#${g.id}">${App.esc(g.title)}</a>`
    ).join('');
    const body = groups.map(g => {
      const list = (g.cards || []).filter(Boolean);
      // 单卡分组用单列（限宽），多卡分组用自适应两列：避免一张卡旁边留半行空白。
      // 2026-11-24：单卡但内容很宽的卡片（如质量保障的大表格）改用 grid-2，
      // 让它和两列分组右侧对齐，不再缩在 680px 里显得「又窄又长」。
      const wide = (g.cards || []).some(c => typeof c === 'string' && c.includes('data-wide="1"'));
      const cls = (list.length > 1 || wide) ? 'grid-2' : 'grid-1';
      return `
      <section class="settings-group" id="${g.id}">
        <div class="settings-group-head">
          <h3 class="settings-group-title">${App.esc(g.title)}</h3>
          ${g.note ? `<p class="settings-group-note">${App.esc(g.note)}</p>` : ''}
        </div>
        <div class="${cls}">${list.join('')}</div>
      </section>`;
    }).join('');
    return `
      <div class="settings-shell">
        <nav class="settings-nav" aria-label="设置分组">${nav}</nav>
        <div class="settings-body">${body}</div>
      </div>`;
  }

  /**
   * 绑定锚点导航：平滑滚动 + 滚动联动高亮（IntersectionObserver）。
   * 用的是 rootMargin 让「当前阅读的分组」在标题越过顶部时才切换，
   * 避免两个分组交界处高亮来回跳。
   * @param {HTMLElement} view 设置页容器（#app-view）
   */
  function mount(view) {
    const links = [...view.querySelectorAll('.settings-nav-item')];
    const sections = [...view.querySelectorAll('.settings-group')];
    if (!links.length || !sections.length) { return; }

    const byId = new Map(links.map(a => [a.getAttribute('href').slice(1), a]));
    const setActive = id => {
      links.forEach(a => a.classList.toggle('active', a.getAttribute('href') === '#' + id));
    };

    // 点击：平滑滚动（reduced-motion 时交给浏览器默认行为）
    links.forEach(a => a.addEventListener('click', ev => {
      const target = view.querySelector(a.getAttribute('href'));
      if (!target) { return; }
      ev.preventDefault();
      const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      target.scrollIntoView({ behavior: reduce ? 'auto' : 'smooth', block: 'start' });
      setActive(a.getAttribute('href').slice(1));
    }));

    // 滚动联动：以视口上 1/4 处为判定线，谁跨过它谁高亮
    if ('IntersectionObserver' in window) {
      const io = new IntersectionObserver(entries => {
        const visible = entries.filter(e => e.isIntersecting)
          .sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top);
        if (visible.length) { setActive(visible[0].target.id); }
      }, { rootMargin: '-15% 0px -70% 0px', threshold: 0 });
      sections.forEach(s => io.observe(s));
    } else {
      // 老浏览器兜底：滚动时按位置取最后一个已越过分组线的小节
      window.addEventListener('scroll', () => {
        const line = window.innerHeight * 0.25;
        let cur = sections[0].id;
        for (const s of sections) {
          if (s.getBoundingClientRect().top <= line) { cur = s.id; }
        }
        setActive(cur);
      }, { passive: true });
    }
  }

  return { shell, mount };
})();
