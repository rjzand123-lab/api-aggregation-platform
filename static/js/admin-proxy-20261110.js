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
    view.innerHTML = ProxyRender.pageHtml(p, currentMode, running, T);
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
    // 节点管理弹窗（实现见 admin-proxy-nodes-modal-20261110.js）
    document.getElementById('open-nodes-modal')?.addEventListener('click', () => ProxyNodesModal.open());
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
  // 轮询实现见 admin-proxy-poll-20261110.js；这里保持 window.ProxyLoad 原调用方式不变
  window.ProxyLoad = {
    load,
    pollSubUpdated: window.ProxyPoll.pollSubUpdated,
    pollRunning: window.ProxyPoll.pollRunning
  };
})();
