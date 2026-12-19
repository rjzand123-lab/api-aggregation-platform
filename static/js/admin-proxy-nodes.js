/* ============================================================
   管理后台 · 代理节点管理（Clash 风格，admin/proxy.html）
   由 admin-proxy-20261110.js 在 mihomo 模式下挂载到 #nodes-mount。
   功能：分组树浏览、节点排序（延迟/名称）、点击切换、全部测速。
   ============================================================ */
'use strict';

window.ProxyNodes = (() => {
  const T = (s) => { const d = document.createElement('div'); d.textContent = s == null ? '' : String(s); return d.innerHTML; };
  // 属性位置需连引号一起转义，textContent 方案不转义引号，不能用于属性
  const A = (s) => String(s == null ? '' : s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  let sortBy = 'delay';

  function mount(container) {
    container.innerHTML = `
      <div class="card" style="padding:0;overflow:hidden;">
        <div class="view-head" style="padding:16px 20px;border-bottom:1px solid var(--border);">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:12px;">
            <h2 style="margin:0;">节点管理</h2>
            <div style="display:flex;gap:8px;align-items:center;">
              <span class="badge err" id="node-status">已停止</span>
              <button type="button" class="btn sm ghost" id="node-refresh">🔄 刷新</button>
              <button type="button" class="btn sm primary" id="node-test-all">⚡ 全部测速</button>
            </div>
          </div>
          <div style="display:flex;gap:8px;align-items:center;">
            <input type="text" id="node-search" placeholder="🔍 搜索节点..."
                   style="flex:1;max-width:300px;padding:6px 10px;border:1px solid var(--border);border-radius:6px;font-size:var(--fs-1, 11px);color:var(--text);background:var(--bg);">
            <select id="node-sort"
                    style="padding:6px 10px;border:1px solid var(--border);border-radius:6px;font-size:var(--fs-1, 11px);color:var(--text);background:var(--bg);cursor:pointer;">
              <option value="delay">按延迟排序</option>
              <option value="name">按名称排序</option>
            </select>
          </div>
        </div>
        <div style="display:flex;height:calc(100vh - 280px);min-height:400px;">
          <div id="group-tabs" style="width:180px;border-right:1px solid var(--border);overflow-y:auto;padding:8px 0;"></div>
          <div id="node-grid" style="flex:1;overflow-y:auto;padding:16px;"><div class="loading">加载节点中…</div></div>
        </div>
      </div>`;

    const nodeGrid = container.querySelector('#node-grid');
    const groupTabs = container.querySelector('#group-tabs');
    let currentGroup = 'AI服务';
    let searchKeyword = '';

    container.querySelector('#node-search').addEventListener('input', (e) => {
      searchKeyword = e.target.value.toLowerCase();
      renderNodes(window._proxyData);
    });

    // 排序方式切换
    container.querySelector('#node-sort').addEventListener('change', (e) => {
      sortBy = e.target.value;
      renderNodes(window._proxyData);
    });

    const sortNodes = (nodes) => {
      const arr = [...nodes];
      if (sortBy === 'name') arr.sort((a, b) => a.name.localeCompare(b.name, 'zh'));
      else arr.sort((a, b) => (a.delay ?? 99999) - (b.delay ?? 99999));
      return arr;
    };

    const renderNodes = (d) => {
      window._proxyData = d;
      const statusEl = container.querySelector('#node-status');
      if (statusEl) { statusEl.className = 'badge ' + (d.running ? 'ok' : 'err'); statusEl.textContent = d.running ? '运行中' : '已停止'; }
      if (!d.running) {
        nodeGrid.innerHTML = '<div style="text-align:center;padding:40px;color:var(--text-secondary);"><p style="font-size:var(--fs-4, 22px);margin-bottom:12px;">⚠️</p><p>mihomo 未运行，无法获取节点。<br>请先启动。</p></div>';
        groupTabs.innerHTML = ''; return;
      }
      const groups = d.groups || {};
      const allNodes = d.nodes || [];
      const aiNow = d.ai_now || '';
      const groupNames = Object.keys(groups);
      groupTabs.innerHTML = groupNames.map(g => {
        const nodeCount = groups[g].all?.length || groups[g].proxies?.length || 0;
        const isActive = g === currentGroup;
        const currentNow = groups[g].now ? T(groups[g].now.substring(0, 15)) + '...' : '—';
        return `
          <div class="group-tab ${isActive ? 'active' : ''}" data-group="${A(g)}"
               style="padding:12px 16px;border-left:4px solid ${isActive ? 'var(--primary)' : 'transparent'};margin-bottom:6px;font-size:var(--fs-1, 11px);cursor:pointer;transition:all 0.2s;${isActive ? 'background:linear-gradient(90deg, rgba(59,130,246,0.08) 0%, transparent 100%);box-shadow:inset 0 0 0 1px rgba(59,130,246,0.15);' : 'background:transparent;'}">
            <div style="font-weight:${isActive ? '700' : '500'};color:${isActive ? 'var(--primary)' : 'var(--text)'};margin-bottom:6px;font-size:var(--fs-1, 11px);">${T(g)}</div>
            <div style="font-size:var(--fs-1, 11px);color:${isActive ? 'var(--primary)' : 'var(--text-secondary)'};opacity:${isActive ? '0.85' : '1'};">
              ${currentNow} · ${nodeCount}个节点
            </div>
          </div>`;
      }).join('');
      groupTabs.querySelectorAll('.group-tab').forEach(tab => {
        tab.addEventListener('click', () => { currentGroup = tab.dataset.group; renderNodes(d); });
      });
      const gd = groups[currentGroup];
      const nodeList = gd && gd.all ? gd.all.map(name => {
        const n = allNodes.find(x => x.name === name);
        return n || { name, type: '—', delay: null, alive: false };
      }) : [];
      const filtered = searchKeyword ? nodeList.filter(n => n.name.toLowerCase().includes(searchKeyword)) : nodeList;
      const sorted = sortNodes(filtered);
      window.ProxyNodesRender.renderNodeGrid(nodeGrid, sorted, aiNow, searchKeyword);
      window.ProxyNodesRender.bindNodeActions(nodeGrid, currentGroup, loadNodes);
    };

    const getCachedDelay = (nodeName) => {
      try {
        const cacheKey = 'node_delay_' + nodeName;
        const cached = localStorage.getItem(cacheKey);
        if (!cached) return null;
        const data = JSON.parse(cached);
        if (Date.now() - data.timestamp > 5 * 60 * 1000) { localStorage.removeItem(cacheKey); return null; }
        // delay<=0 无效，不入缓存
        if (!data.delay || data.delay <= 0) { localStorage.removeItem(cacheKey); return null; }
        return data.delay;
      } catch { return null; }
    };

    const loadNodes = async () => {
      nodeGrid.innerHTML = '<div class="loading">加载节点中…</div>';
      try {
        const d = await Api.call('/api/admin?route=proxy_nodes');
        if (d.nodes) d.nodes.forEach(n => { const cached = getCachedDelay(n.name); if (cached !== null) n.delay = cached; });
        renderNodes(d);
      } catch (e) { AdminCommon.apiErr(e); }
    };

    container.querySelector('#node-refresh').addEventListener('click', loadNodes);
    container.querySelector('#node-test-all').addEventListener('click', async () => {
      const cards = [...nodeGrid.querySelectorAll('.node-card')];
      const buttons = cards.map(card => card.querySelector('.node-test')).filter(Boolean);
      let idx = 0;
      const run = async () => { while (idx < buttons.length) { buttons[idx++].click(); await new Promise(r => setTimeout(r, 50)); } };
      await Promise.all(Array.from({ length: Math.min(10, buttons.length) }, run));
    });
    loadNodes();
  }

  return { mount };
})();
