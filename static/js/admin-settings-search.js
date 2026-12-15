/* 系统设置页顶部搜索：按开关名称/说明定位卡片，点结果直接打开对应分组并高亮。 */
'use strict';

(function () {
  const T = App.esc;
  const STYLE = [
    '.settings-search{position:relative;margin-bottom:16px}',
    '.settings-search-input{width:100%;box-sizing:border-box;padding:10px 14px;font-size:var(--fs-2,15px);border-radius:12px;border:1px solid rgba(127,127,160,.3);background:var(--panel);color:var(--ink)}',
    '.settings-search-input:focus{outline:none;border-color:rgba(110,140,255,.6)}',
    '.settings-search-results{position:absolute;left:0;right:0;top:calc(100% + 6px);z-index:30;max-height:320px;overflow-y:auto;padding:6px;border-radius:12px;border:1px solid var(--line-soft);background:var(--panel);box-shadow:var(--shadow-card)}',
    '.settings-search-hit{display:flex;justify-content:space-between;gap:12px;width:100%;padding:9px 10px;border:none;border-radius:8px;background:transparent;color:var(--ink);font-size:var(--fs-2,15px);text-align:left;cursor:pointer}',
    '.settings-search-hit:hover,.settings-search-hit:focus-visible{background:var(--hover);outline:none}',
    '.settings-search-hit-group{color:var(--ink-dim);font-size:var(--fs-1,11px);white-space:nowrap}',
    '.settings-search-empty{padding:10px;color:var(--ink-dim);font-size:var(--fs-1,11px)}',
    '.card.settings-hit{outline:2px solid rgba(110,140,255,.65);outline-offset:2px}',
  ].join('');

  function injectStyle() {
    if (document.getElementById('settings-search-style')) return;
    const st = document.createElement('style');
    st.id = 'settings-search-style';
    st.textContent = STYLE;
    document.head.appendChild(st);
  }

  function cardTitle(card) {
    const el = card.querySelector('b, .card-t');
    return el ? el.textContent.trim() : '未命名设置项';
  }

  function buildIndex(view) {
    const list = [];
    view.querySelectorAll('.settings-pane > .card').forEach(card => {
      const pane = card.closest('.settings-pane');
      const groupId = pane ? pane.id.replace(/^pane-/, '') : '';
      const groupBtn = view.querySelector('[data-settings-group="' + groupId + '"]');
      const groupTitle = groupBtn ? ((groupBtn.querySelector('.settings-tile-title') || {}).textContent || '') : '';
      list.push({
        card, groupId, groupTitle,
        title: cardTitle(card),
        text: (card.textContent || '').replace(/\s+/g, ' '),
      });
    });
    return list;
  }

  function openHit(view, it) {
    view.querySelectorAll('.settings-hit').forEach(el => el.classList.remove('settings-hit'));
    const groupBtn = view.querySelector('[data-settings-group="' + it.groupId + '"]');
    if (!groupBtn) return;
    groupBtn.click();
    const slot = view.querySelector('.settings-modal-slot') || document.querySelector('.settings-modal-slot');
    if (slot && slot.contains(it.card)) {
      it.card.classList.add('settings-hit');
      it.card.scrollIntoView({ block: 'center' });
      setTimeout(() => it.card.classList.remove('settings-hit'), 2500);
    }
  }

  function render(view, index, box, query) {
    const q = query.trim().toLowerCase();
    if (!q) { box.hidden = true; box.innerHTML = ''; return; }
    const hits = index.filter(it => it.title.toLowerCase().includes(q) || it.text.toLowerCase().includes(q));
    box.hidden = false;
    if (!hits.length) {
      box.innerHTML = '<div class="settings-search-empty">没有找到匹配的设置项，换个关键词试试</div>';
      return;
    }
    box.innerHTML = hits.map((it, i) =>
      '<button type="button" class="settings-search-hit" data-search-hit="' + i + '">' +
        '<span class="settings-search-hit-title">' + T(it.title) + '</span>' +
        '<span class="settings-search-hit-group">' + T(it.groupTitle) + '</span>' +
      '</button>'
    ).join('');
    box.querySelectorAll('[data-search-hit]').forEach(btn => {
      btn.addEventListener('click', () => {
        const it = hits[+btn.getAttribute('data-search-hit')];
        if (!it) return;
        box.hidden = true;
        openHit(view, it);
      });
    });
  }

  function mount(view) {
    if (!view.querySelector('.settings-tiles') || view.querySelector('.settings-search')) return;
    injectStyle();
    const wrap = document.createElement('div');
    wrap.className = 'settings-search';
    wrap.innerHTML = '<input type="search" class="settings-search-input" id="settings-search-input" placeholder="搜开关：输入名称，例如 会话粘性、载荷、调试" autocomplete="off" aria-label="搜索系统设置">' +
      '<div class="settings-search-results" id="settings-search-results" hidden></div>';
    const tiles = view.querySelector('.settings-tiles');
    tiles.parentNode.insertBefore(wrap, tiles);
    const input = wrap.querySelector('#settings-search-input');
    const box = wrap.querySelector('#settings-search-results');
    const index = buildIndex(view);
    input.addEventListener('input', () => render(view, index, box, input.value));
    input.addEventListener('keydown', e => {
      if (e.key === 'Escape') { input.value = ''; render(view, index, box, ''); }
    });
  }

  function boot() {
    const view = document.getElementById('app-view');
    if (!view) return;
    mount(view);
    new MutationObserver(() => mount(view)).observe(view, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', boot);
  else boot();
})();
