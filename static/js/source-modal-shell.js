/* 源弹窗新版布局壳：左侧分节目录 + 右侧当前节内容（管理端/用户端共用）。
   用法：App.modal 之后调 SourceModalShell.enhance(close.root)。
   约定：弹窗内每个 .fsec 是一个分节；只切换显示，不移动节点（保住表单关联）。 */
'use strict';

const SourceModalShell = (() => {
  function titleOf(sec) {
    const b = sec.querySelector('.fsec-t b');
    return (b ? b.textContent : (sec.querySelector('.fsec-h')?.textContent || '')).trim();
  }

  /** 把弹窗正文改成「目录 + 内容」两栏，返回 {show(i)} */
  function enhance(root) {
    if (!root || !root.querySelector) return null;
    const modal = root.querySelector('.modal') || root;
    if (!modal || modal.dataset.shellDone) return null;
    const body = modal.querySelector('.modal-body');
    if (!body) return null;
    const secs = Array.from(body.querySelectorAll('.fsec'));
    if (secs.length < 2) return null;
    modal.dataset.shellDone = '1';
    modal.classList.add('modal-shell');
    body.classList.add('shell-body');

    const nav = document.createElement('nav');
    nav.className = 'shell-nav';
    nav.setAttribute('aria-label', '分节目录');
    const navItems = [];
    secs.forEach((sec, i) => {
      const title = titleOf(sec) || ('第 ' + (i + 1) + ' 节');
      const desc = (sec.querySelector('.fsec-t span')?.textContent || '').trim();
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'shell-nav-item' + (i === 0 ? ' is-on' : '');
      btn.setAttribute('aria-current', i === 0 ? 'true' : 'false');
      btn.innerHTML = '<span class="shell-nav-n">' + (i + 1) + '</span><span class="shell-nav-t">' + App.esc(title) + '</span>';
      btn.title = desc;
      btn.addEventListener('click', () => show(i));
      nav.appendChild(btn);
      navItems.push(btn);
      sec.classList.add('shell-pane');
      if (i !== 0) sec.classList.add('is-off');
    });
    body.insertBefore(nav, body.firstChild);

    function show(i) {
      secs.forEach((s, k) => s.classList.toggle('is-off', k !== i));
      navItems.forEach((b, k) => {
        b.classList.toggle('is-on', k === i);
        b.setAttribute('aria-current', k === i ? 'true' : 'false');
      });
      const active = navItems[i];
      if (active && active.scrollIntoView) active.scrollIntoView({ block: 'nearest' });
    }
    // 校验失败时自动切到出错字段所在分节（隐藏节里的 required 不聚焦会静默拦住提交）
    modal.addEventListener('invalid', e => {
      const sec = e.target && e.target.closest ? e.target.closest('.fsec') : null;
      const idx = secs.indexOf(sec);
      if (idx >= 0) show(idx);
    }, true);
    return { show };
  }

  return { enhance };
})();
