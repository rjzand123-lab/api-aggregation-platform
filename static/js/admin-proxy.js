/* ============================================================
   管理后台 · 代理设置（admin/proxy.html）- 主文件
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;

  function getModeFromConfig(p) {
    if (p.mode === 'mihomo') return p.tun_enable ? 'tun' : 'system';
    return 'off';
  }
  function getConfigFromMode(modeValue) {
    if (modeValue === 'tun') return { mode: 'mihomo', tun_enable: true };
    if (modeValue === 'system') return { mode: 'mihomo', tun_enable: false };
    return { mode: 'manual' };
  }

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let p;
    try { p = await Api.call('/api/admin.php?route=proxy_get'); } catch (e) { return AdminCommon.apiErr(e); }
    window._proxyData = p;
    const currentMode = getModeFromConfig(p);
    const running = !!p.mihomo_running;
    const subs = Array.isArray(p.sub_url) ? p.sub_url : (p.sub_url ? [p.sub_url] : ['']);
    view.innerHTML = `
      <div class="view-head"><h2>代理设置</h2></div>
      <div class="card" style="max-width:900px;">
        <p class="modal-sub" style="margin-bottom:14px;">配置全局代理。在「API源」编辑中勾选「走代理」的源，其请求会经此代理转发。</p>
        <div style="margin-bottom:20px;">
          <label style="display:block;margin-bottom:8px;font-weight:600;">代理模式</label>
          <div class="mode-toggle">
            <button class="mode-btn ${currentMode === 'tun' ? 'active' : ''}" data-mode="tun">🔌 虚拟网卡</button>
            <button class="mode-btn ${currentMode === 'system' ? 'active' : ''}" data-mode="system">🖥️ 系统代理</button>
            <button class="mode-btn ${currentMode === 'off' ? 'active' : ''}" data-mode="off">❌ 关闭</button>
          </div>
        </div>
        <div id="mihomo-panel" style="${currentMode !== 'off' ? '' : 'display:none;'}">
          <div style="margin-bottom:12px;display:flex;justify-content:space-between;align-items:center;">
            <h3 style="margin:0;">订阅管理</h3>
            <div style="display:flex;gap:8px;">
              <button type="button" class="btn sm ghost" id="sub-import">📥 导入</button>
              <button type="button" class="btn sm ghost" id="sub-update-all">🔄 更新全部</button>
              <button type="button" class="btn sm primary" id="sub-add-new">+ 添加</button>
            </div>
          </div>
          <div id="sub-cards" style="display:grid;grid-template-columns:repeat(auto-fill,minmax(280px,1fr));gap:12px;margin-bottom:16px;"></div>
          <label style="margin-top:10px;display:block;">本地代理端口</label>
          <input type="number" id="mihomo_port" value="${T(p.port || 7890)}" min="1" max="65535" style="width:120px;">
          <p class="hint">mihomo 会解析订阅、自动测速选可用节点；国内域名/IP 直连，国外走代理。</p>
          <div style="margin-top:14px;padding:12px;background:var(--bg-2);border-radius:8px;border:1px solid var(--line);">
            <div style="font-weight:600;font-size:14px;margin-bottom:10px;">⚡ 自动测速配置</div>
            <label style="display:block;margin-bottom:5px;font-size:13px;">测速间隔</label>
            <select id="speed_test_interval" style="width:100%;padding:8px;margin-bottom:10px;border:1px solid var(--line);border-radius:4px;background:var(--panel);color:var(--text);">
              <option value="1800" ${(p.speed_test_interval || 86400) === 1800 ? 'selected' : ''}>30 分钟</option>
              <option value="3600" ${(p.speed_test_interval || 86400) === 3600 ? 'selected' : ''}>1 小时</option>
              <option value="21600" ${(p.speed_test_interval || 86400) === 21600 ? 'selected' : ''}>6 小时</option>
              <option value="43200" ${(p.speed_test_interval || 86400) === 43200 ? 'selected' : ''}>12 小时</option>
              <option value="86400" ${(p.speed_test_interval || 86400) === 86400 || !p.speed_test_interval ? 'selected' : ''}>24 小时（推荐）</option>
              <option value="172800" ${(p.speed_test_interval || 86400) === 172800 ? 'selected' : ''}>48 小时</option>
              <option value="604800" ${(p.speed_test_interval || 86400) === 604800 ? 'selected' : ''}>7 天</option>
            </select>
            <label style="display:block;margin-bottom:5px;font-size:13px;">测速地址</label>
            <select id="speed_test_url_preset" style="width:100%;padding:8px;margin-bottom:8px;border:1px solid var(--line);border-radius:4px;background:var(--panel);color:var(--text);">
              <option value="http://www.gstatic.com/generate_204" ${(p.speed_test_url || 'http://www.gstatic.com/generate_204') === 'http://www.gstatic.com/generate_204' ? 'selected' : ''}>Google Gstatic（默认）</option>
              <option value="http://cp.cloudflare.com/generate_204" ${(p.speed_test_url || '') === 'http://cp.cloudflare.com/generate_204' ? 'selected' : ''}>Cloudflare</option>
              <option value="http://detectportal.firefox.com/success.txt" ${(p.speed_test_url || '') === 'http://detectportal.firefox.com/success.txt' ? 'selected' : ''}>Firefox Portal</option>
              <option value="custom" ${!['http://www.gstatic.com/generate_204', 'http://cp.cloudflare.com/generate_204', 'http://detectportal.firefox.com/success.txt', ''].includes(p.speed_test_url || '') ? 'selected' : ''}>自定义...</option>
            </select>
            <input type="text" id="speed_test_url" value="${T(p.speed_test_url || 'http://www.gstatic.com/generate_204')}" placeholder="http://www.gstatic.com/generate_204" style="width:100%;padding:8px;border:1px solid var(--line);border-radius:4px;background:var(--panel);color:var(--text);" ${['http://www.gstatic.com/generate_204', 'http://cp.cloudflare.com/generate_204', 'http://detectportal.firefox.com/success.txt', ''].includes(p.speed_test_url || '') ? 'style="display:none;"' : ''}>
          </div>
          <div class="row" style="margin-top:14px;align-items:center;gap:8px;">
            <span>mihomo 状态：</span>
            <span class="badge ${running ? 'ok' : 'err'}" id="mihomo-status">${running ? '运行中' : '已停止'}</span>
            <button type="button" class="btn sm ghost" id="mihomo-start">启动</button>
            <button type="button" class="btn sm ghost" id="mihomo-stop">停止</button>
            <button type="button" class="btn sm ghost" id="mihomo-update">更新订阅</button>
            <button type="button" class="btn sm primary" id="open-nodes-modal">📊 节点管理</button>
          </div>
        </div>
        <div id="manual-panel" style="${currentMode === 'off' ? '' : 'display:none;'}">
          <label>代理类型</label>
          <select id="m_type">
            <option value="http" ${p.type === 'http' ? 'selected' : ''}>HTTP</option>
            <option value="https" ${p.type === 'https' ? 'selected' : ''}>HTTPS</option>
            <option value="socks5" ${p.type === 'socks5' ? 'selected' : ''}>SOCKS5</option>
            <option value="socks4" ${p.type === 'socks4' ? 'selected' : ''}>SOCKS4</option>
          </select>
          <div class="row">
            <div><label>代理地址（主机/IP）</label><input type="text" id="m_host" value="${T(p.host || '')}" placeholder="如 127.0.0.1"></div>
            <div><label>端口</label><input type="number" id="m_port" value="${T(p.port || '')}" min="1" max="65535"></div>
          </div>
          <div class="row">
            <div><label>用户名（可选）</label><input type="text" id="m_user" value="${T(p.user || '')}" autocomplete="off"></div>
            <div><label>密码（可选）</label><input type="password" id="m_pass" value="${T(p.pass || '')}" autocomplete="new-password"></div>
          </div>
          <p class="hint">留空代理地址 = 不使用代理（所有源直连）。</p>
        </div>
        <div class="modal-actions" style="margin-top:16px;">
          <button type="button" class="btn primary" id="proxy-save">保存</button>
        </div>
      </div>`;
    // 渲染订阅卡片
    const subCardsContainer = document.getElementById('sub-cards');
    subs.forEach((s, i) => subCardsContainer.appendChild(ProxySub.createSubCard(s, i, subs)));
    // 模式切换
    document.querySelectorAll('.mode-btn').forEach(btn => {
      btn.addEventListener('click', () => {
        document.querySelectorAll('.mode-btn').forEach(b => b.classList.remove('active'));
        btn.classList.add('active');
        const mode = btn.dataset.mode;
        document.getElementById('mihomo-panel').style.display = mode !== 'off' ? '' : 'none';
        document.getElementById('manual-panel').style.display = mode === 'off' ? '' : 'none';
      });
    });
    // 测速地址预设切换
    document.getElementById('speed_test_url_preset')?.addEventListener('change', function() {
      const customInput = document.getElementById('speed_test_url');
      if (this.value === 'custom') { customInput.style.display = ''; customInput.focus(); }
      else { customInput.style.display = 'none'; customInput.value = this.value; }
    });
    // 订阅操作
    document.getElementById('sub-add-new')?.addEventListener('click', () => {
      const url = prompt('请输入订阅链接:');
      if (url && url.trim()) {
        const container = document.getElementById('sub-cards');
        const idx = container.children.length;
        container.appendChild(ProxySub.createSubCard(url.trim(), idx, [...subs, url.trim()]));
        App.flash('已添加新订阅');
      }
    });
    document.getElementById('sub-import')?.addEventListener('click', () => {
      const text = prompt('粘贴订阅链接（每行一个）:');
      if (text) {
        const urls = text.split('\n').map(u => u.trim()).filter(u => u);
        const container = document.getElementById('sub-cards');
        let startIdx = container.children.length;
        urls.forEach((url, offset) => container.appendChild(ProxySub.createSubCard(url, startIdx + offset, [])));
        App.flash(`已导入 ${urls.length} 个订阅`);
      }
    });
    document.getElementById('sub-update-all')?.addEventListener('click', async () => {
      if (!confirm('确定要更新所有订阅吗？')) return;
      try {
        const r = await Api.call('/api/admin.php?route=mihomo_control', { method: 'POST', body: { action: 'update' }, csrf: true });
        // 提交只写 update.flag，cron 下一个整分钟才真正拉取更新；
        // 立即 load() 会读到旧时间戳（表现为"许久之前"），故改为轮询等待时间戳变化后再刷新
        const before = window._proxyData?.sub_updated?.[0];
        App.flash(r.message || '已提交，cron 将在 1 分钟内处理');
        window.ProxyLoad.pollSubUpdated(before);
      } catch (e) { AdminCommon.apiErr(e); }
    });
    // mihomo 控制（start/stop 同订阅更新一样走 flag → cron 异步处理，需轮询状态变化）
    const mihomoAct = async (action) => {
      try {
        const r = await Api.call('/api/admin.php?route=mihomo_control', { method: 'POST', body: { action }, csrf: true });
        const beforeRunning = !!window._proxyData?.mihomo_running;
        App.flash(r.message || '操作完成');
        if (action === 'start' || action === 'stop') {
          window.ProxyLoad.pollRunning(action === 'start'); // 期望状态：start→true, stop→false
        } else if (action === 'update') {
          const beforeTs = window._proxyData?.sub_updated?.[0];
          window.ProxyLoad.pollSubUpdated(beforeTs);
        }
      } catch (e) { AdminCommon.apiErr(e); }
    };
    document.getElementById('mihomo-start')?.addEventListener('click', () => mihomoAct('start'));
    document.getElementById('mihomo-stop')?.addEventListener('click', () => mihomoAct('stop'));
    document.getElementById('mihomo-update')?.addEventListener('click', () => mihomoAct('update'));
    // 节点管理弹窗
    document.getElementById('open-nodes-modal')?.addEventListener('click', () => {
      const close = App.modal(`
        <div class="modal modal-wide">
          <button class="modal-close" data-close>×</button>
          <h3>📊 节点管理</h3>
          <div id="modal-nodes-container" style="min-height:400px;"></div>
        </div>`);
      setTimeout(() => {
        const container = document.getElementById('modal-nodes-container');
        if (container && window.ProxyNodes) window.ProxyNodes.mount(container);
      }, 100);
    });
    // 保存
    document.getElementById('proxy-save').addEventListener('click', async () => {
      const activeModeBtn = document.querySelector('.mode-btn.active');
      const modeValue = activeModeBtn?.dataset.mode || 'off';
      const config = getConfigFromMode(modeValue);
      const body = modeValue !== 'off'
        ? { ...config, sub_url: [...document.querySelectorAll('.sub-url-value')].map(i => i.value).filter(v => v),
            port: +document.getElementById('mihomo_port').value,
            speed_test_interval: +document.getElementById('speed_test_interval').value,
            speed_test_url: document.getElementById('speed_test_url').value.trim() }
        : { ...config, type: document.getElementById('m_type').value, host: document.getElementById('m_host').value.trim(),
            port: +document.getElementById('m_port').value, user: document.getElementById('m_user').value, pass: document.getElementById('m_pass').value };
      try {
        await Api.call('/api/admin.php?route=proxy_save', { method: 'POST', body, csrf: true });
        App.flash('已保存'); load();
      } catch (e) { AdminCommon.apiErr(e); }
    });
  }

  load();
  window.ProxyLoad = {
    load,
    // 订阅更新轮询：cron 每整分钟执行 keepalive.sh，提交后每隔 10s 对比 sub_updated 时间戳，
    // 变化（即配置已重新生成）后刷新页面；最多等 3 分钟，超时仅提醒不阻塞。
    pollSubUpdated: async (beforeTs) => {
      for (let i = 0; i < 18; i++) {
        await new Promise(r => setTimeout(r, 10000));
        try {
          const p = await Api.call('/api/admin.php?route=proxy_get');
          const now = p.sub_updated?.[0];
          if (now && now !== beforeTs) {
            window._proxyData = p;
            App.flash('订阅更新完成');
            load();
            return;
          }
        } catch (e) { /* 轮询中的瞬时失败忽略，下一轮重试 */ }
      }
      App.flash('订阅更新仍在后台处理，请稍后刷新查看');
    },
    // 轮询 mihomo 运行状态直到达到期望值（start→true / stop→false），每 5s 一次，最多等 2 分钟
    pollRunning: async (expectRunning) => {
      for (let i = 0; i < 24; i++) {
        await new Promise(r => setTimeout(r, 5000));
        try {
          const p = await Api.call('/api/admin.php?route=proxy_get');
          if (!!p.mihomo_running === expectRunning) {
            window._proxyData = p;
            App.flash(expectRunning ? 'mihomo 已启动' : 'mihomo 已停止');
            load();
            return;
          }
        } catch (e) { /* 忽略瞬时失败 */ }
      }
      App.flash('mihomo 状态变更较慢，请稍后刷新查看');
    }
  };
})();
