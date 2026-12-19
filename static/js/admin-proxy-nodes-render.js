/* 代理节点 · 节点卡片渲染 + 事件绑定 */
'use strict';
{
  const T = (s) => { const d = document.createElement('div'); d.textContent = s == null ? '' : String(s); return d.innerHTML; };
  // 属性位置需连引号一起转义，textContent 方案不转义引号，不能用于属性
  const A = (s) => String(s == null ? '' : s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const typeTag = (t) => ({ Vless: 'VLESS', Trojan: 'Trojan', Hysteria2: 'HY2', Shadowsocks: 'SS', Vmess: 'VMess', Http: 'HTTP', Socks5: 'SOCKS5' }[t] || t || '—');

  function renderNodeGrid(nodeGrid, sorted, aiNow, searchKeyword) {
    if (sorted.length === 0) {
      nodeGrid.innerHTML = `<div style="text-align:center;padding:40px;color:var(--text-secondary);"><p>暂无节点${searchKeyword ? '（无匹配搜索结果）' : ''}</p></div>`;
      return;
    }
    nodeGrid.innerHTML = `
      <div style="display:grid;grid-template-columns:repeat(auto-fill, minmax(280px, 1fr));gap:16px;">
        ${sorted.map(n => {
          const isSelected = n.name === aiNow;
          // delay<=0（mihomo 对失败测试记录 0）视为无效延迟，显示超时
          const invalidDelay = n.delay === null || n.delay <= 0;
          const delayClass = invalidDelay ? 'off' : n.delay < 200 ? 'ok' : n.delay < 500 ? 'mid' : 'warn';
          const delayText = invalidDelay ? '超时' : `${n.delay}ms`;
          return `
            <div class="node-card ${isSelected ? 'selected' : ''}" data-node="${A(n.name)}"
                 style="padding:14px;border:2px solid ${isSelected ? 'var(--primary)' : 'var(--border)'};border-radius:8px;cursor:pointer;transition:all 0.2s;position:relative;${isSelected ? 'background:rgba(59,130,246,0.04);box-shadow:0 0 0 1px var(--primary), 0 2px 8px rgba(59,130,246,0.12);' : ''}"
                 onmouseover="this.style.borderColor='${isSelected ? 'var(--primary)' : 'var(--primary-light)'}'; this.style.boxShadow='0 2px 12px rgba(59,130,246,0.15)'"
                 onmouseout="this.style.borderColor='${isSelected ? 'var(--primary)' : 'var(--border)'}'; this.style.boxShadow='${isSelected ? '0 0 0 1px var(--primary), 0 2px 8px rgba(59,130,246,0.12)' : 'none'}'">
              ${isSelected ? '<div style="position:absolute;top:10px;right:10px;width:10px;height:10px;background:var(--primary);border-radius:50%;box-shadow:0 0 0 2px rgba(59,130,246,0.2);"></div>' : ''}
              <div style="font-weight:600;font-size:var(--fs-1, 11px);margin-bottom:10px;padding-right:24px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;" title="${A(n.name)}">
                ${T(n.name)}
              </div>
              <div style="display:flex;gap:6px;margin-bottom:10px;flex-wrap:wrap;">
                <span class="badge off" style="font-size:var(--fs-1, 11px);">${typeTag(n.type)}</span>
                <span class="badge ${delayClass}" style="font-size:var(--fs-1, 11px);">${delayText}</span>
                <span class="badge ${n.alive ? 'ok' : 'err'}" style="font-size:var(--fs-1, 11px);">${n.alive ? '可用' : '不可用'}</span>
              </div>
              <div style="display:flex;gap:6px;">
                <button type="button" class="btn xs ghost node-select" style="flex:1;" ${isSelected ? 'disabled' : ''}>
                  ${isSelected ? '✓ 已选中' : '选择'}
                </button>
                <button type="button" class="btn xs ghost node-test" style="flex:1;">⚡ 测速</button>
              </div>
            </div>`;
        }).join('')}
      </div>`;
  }

  function bindNodeActions(grid, group, loadNodes) {
    grid.querySelectorAll('.node-card').forEach(card => {
      const newCard = card.cloneNode(true);
      card.parentNode.replaceChild(newCard, card);
    });
    grid.querySelectorAll('.node-select').forEach(btn => btn.addEventListener('click', async (ev) => {
      ev.stopPropagation();
      const node = btn.closest('.node-card').dataset.node;
      try {
        await Api.call('/api/admin?route=proxy_node_select', { method: 'POST', body: { group, node }, csrf: true });
        App.flash('已切换到：' + node);
        loadNodes();
      } catch (e) { AdminCommon.apiErr(e); }
    }));
    grid.querySelectorAll('.node-test').forEach(btn => btn.addEventListener('click', async (ev) => {
      ev.stopPropagation();
      const node = btn.closest('.node-card').dataset.node;
      const card = btn.closest('.node-card');
      const bd = card.querySelector('.badge:nth-child(2)');
      const oldText = bd.textContent; const oldClass = bd.className;
      bd.className = 'badge mid'; bd.textContent = '测速中...';
      try {
        const r = await ProxyNodesUtil.testNodeDirect(node);
        if (r.delay <= 0) throw new Error('delay invalid');
        bd.className = 'badge ' + (r.delay < 200 ? 'ok' : r.delay < 500 ? 'mid' : 'warn');
        bd.textContent = r.delay + 'ms';
        localStorage.setItem('node_delay_' + node, JSON.stringify({ delay: r.delay, timestamp: Date.now() }));
        if (window._proxyData) { const n = window._proxyData.nodes?.find(x => x.name === node); if (n) n.delay = r.delay; }
      } catch (e) {
        bd.className = 'badge err'; bd.textContent = '失败';
        setTimeout(() => { bd.className = oldClass; bd.textContent = oldText; }, 2000);
      }
    }));
    grid.querySelectorAll('.node-card').forEach(card => card.addEventListener('click', (ev) => {
      if (ev.target.closest('.node-test') || ev.target.closest('.node-select')) return;
      const selectBtn = card.querySelector('.node-select');
      if (selectBtn && !selectBtn.disabled) selectBtn.click();
    }));
  }

  window.ProxyNodesRender = { renderNodeGrid, bindNodeActions };
}
