/* ============================================================
   管理后台 · 代理设置 — 订阅卡片管理
   ============================================================ */
'use strict';

window.ProxySub = (() => {
  const T = App.esc;

  const formatTime = (ts) => {
    if (!ts) return '从未';
    const d = new Date(ts * 1000);
    const now = Date.now() / 1000;
    const diff = now - ts;
    if (diff < 60) return '刚刚';
    if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
    if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
    return d.toLocaleDateString('zh-CN');
  };

  function createSubCard(s, i, subs) {
    const card = document.createElement('div');
    card.className = 'card sub-card';
    card.dataset.idx = i;
    card.style.cssText = 'padding:12px;border:1px solid var(--border);border-radius:8px;position:relative;';
    card.innerHTML = `
      <div style="display:flex;justify-content:space-between;align-items:start;margin-bottom:8px;">
        <div style="flex:1;overflow:hidden;">
          <div style="font-weight:600;font-size:var(--fs-1, 12px);margin-bottom:4px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">
            订阅 #${i + 1}
          </div>
          <div style="font-size:var(--fs-1, 12px);color:var(--text-secondary);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;" title="${T(s)}">
            ${T(s.substring(0, 50))}${s.length > 50 ? '...' : ''}
          </div>
        </div>
        <button type="button" class="btn xs ghost sub-menu-btn" title="更多操作">⋯</button>
      </div>
      <div style="display:flex;gap:8px;font-size:var(--fs-1, 12px);color:var(--text-secondary);">
        <span>节点: <b class="sub-node-count">-</b></span>
        <span>更新: <b class="sub-updated">${formatTime(window._proxyData?.sub_updated?.[i])}</b></span>
      </div>
      <input type="hidden" class="sub-url-value" value="${T(s)}">`;
    const menuBtn = card.querySelector('.sub-menu-btn');
    menuBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      showContextMenu(card, s, i, subs.length);
    });
    return card;
  }

  function showContextMenu(card, subUrl, idx, totalSubs) {
    document.querySelectorAll('.ctx-menu').forEach(m => m.remove());
    const menu = document.createElement('div');
    menu.className = 'ctx-menu';
    menu.innerHTML = `
      <div class="ctx-menu-item" data-action="update">🔄 更新此订阅</div>
      <div class="ctx-menu-item" data-action="edit">✏️ 编辑链接</div>
      <div class="ctx-menu-item" data-action="copy">📋 复制链接</div>
      ${totalSubs > 1 ? '<div class="ctx-menu-divider"></div><div class="ctx-menu-item danger" data-action="delete">🗑️ 删除订阅</div>' : ''}`;
    const rect = card.getBoundingClientRect();
    menu.style.top = `${rect.bottom + window.scrollY}px`;
    menu.style.left = `${rect.right - 170 + window.scrollX}px`;
    document.body.appendChild(menu);
    const closeMenu = () => { menu.remove(); document.removeEventListener('click', closeMenu); };
    setTimeout(() => document.addEventListener('click', closeMenu), 0);
    menu.querySelectorAll('.ctx-menu-item').forEach(item => {
      item.addEventListener('click', async (e) => {
        e.stopPropagation();
        const action = item.dataset.action;
        if (action === 'update') await updateSubscription(idx);
        else if (action === 'edit') editSubscription(card, subUrl);
        else if (action === 'copy') { await navigator.clipboard.writeText(subUrl); App.flash('已复制到剪贴板'); }
        else if (action === 'delete') { if (confirm('确定要删除这个订阅吗？')) { card.remove(); App.flash('已删除订阅'); } }
        closeMenu();
      });
    });
  }

  async function updateSubscription(idx) {
    try {
      const r = await Api.call('/api/admin.php?route=mihomo_control', { method: 'POST', body: { action: 'update' }, csrf: true });
      // 同「更新全部」：提交只写 update.flag，轮询等待 cron 完成（时间戳变化）后再刷新
      const before = window._proxyData?.sub_updated?.[0];
      App.flash(r.message || '已提交，cron 将在 1 分钟内处理');
      window.ProxyLoad.pollSubUpdated(before);
    } catch (e) { AdminCommon.apiErr(e); }
  }

  function editSubscription(card, currentUrl) {
    const input = card.querySelector('.sub-url-value');
    const newVal = prompt('编辑订阅链接:', input.value);
    if (newVal !== null && newVal.trim()) {
      input.value = newVal.trim();
      const preview = card.querySelector('[title]');
      preview.title = newVal.trim();
      preview.textContent = newVal.trim().substring(0, 50) + (newVal.trim().length > 50 ? '...' : '');
      App.flash('已更新订阅链接');
    }
  }

  return { createSubCard, formatTime };
})();
