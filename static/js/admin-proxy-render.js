/* ============================================================
   管理后台 · 代理设置（admin/proxy.html）· 页面渲染
   职责：只负责生成代理设置页的 HTML 模板（模式切换 / 订阅 / 测速 / 手动代理）。
   关联：admin-proxy-20261110.js 通过 window.ProxyRender.pageHtml 调用；
        依赖全局 App.esc（由调用方以参数 T 传入，保持与原模板一致的转义）。
   ============================================================ */
'use strict';

(function () {
  window.ProxyRender = {
    // 生成整页 HTML；参数与原 load() 中的同名变量一一对应
    pageHtml: function (p, currentMode, running, T) {
      return `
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
            <div style="font-weight:600;font-size:var(--fs-1, 12px);margin-bottom:10px;">⚡ 自动测速配置</div>
            <label style="display:block;margin-bottom:5px;font-size:var(--fs-1, 12px);">测速间隔</label>
            <select id="speed_test_interval" style="width:100%;padding:8px;margin-bottom:10px;border:1px solid var(--line);border-radius:4px;background:var(--panel);color:var(--text);">
              <option value="1800" ${(p.speed_test_interval || 86400) === 1800 ? 'selected' : ''}>30 分钟</option>
              <option value="3600" ${(p.speed_test_interval || 86400) === 3600 ? 'selected' : ''}>1 小时</option>
              <option value="21600" ${(p.speed_test_interval || 86400) === 21600 ? 'selected' : ''}>6 小时</option>
              <option value="43200" ${(p.speed_test_interval || 86400) === 43200 ? 'selected' : ''}>12 小时</option>
              <option value="86400" ${(p.speed_test_interval || 86400) === 86400 || !p.speed_test_interval ? 'selected' : ''}>24 小时（推荐）</option>
              <option value="172800" ${(p.speed_test_interval || 86400) === 172800 ? 'selected' : ''}>48 小时</option>
              <option value="604800" ${(p.speed_test_interval || 86400) === 604800 ? 'selected' : ''}>7 天</option>
            </select>
            <label style="display:block;margin-bottom:5px;font-size:var(--fs-1, 12px);">测速地址</label>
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
          <div class="ff">
            <select id="m_type">
              <option value="http" ${p.type === 'http' ? 'selected' : ''}>HTTP</option>
              <option value="https" ${p.type === 'https' ? 'selected' : ''}>HTTPS</option>
              <option value="socks5" ${p.type === 'socks5' ? 'selected' : ''}>SOCKS5</option>
              <option value="socks4" ${p.type === 'socks4' ? 'selected' : ''}>SOCKS4</option>
            </select>
            <label>代理类型</label>
          </div>
          <div class="row">
            <div class="ff">
              <input type="text" id="m_host" value="${T(p.host || '')}" placeholder=" ">
              <label>代理地址（主机/IP）</label>
            </div>
            <div class="ff">
              <input type="number" id="m_port" value="${T(p.port || '')}" min="1" max="65535" placeholder=" ">
              <label>端口</label>
            </div>
          </div>
          <p class="ff-hint">例：127.0.0.1</p>
          <div class="row">
            <div class="ff">
              <input type="text" id="m_user" value="${T(p.user || '')}" autocomplete="off" placeholder=" ">
              <label>用户名（可选）</label>
            </div>
            <div class="ff">
              <input type="password" id="m_pass" value="${T(p.pass || '')}" autocomplete="new-password" placeholder=" ">
              <label>密码（可选）</label>
            </div>
          </div>
          <p class="hint">留空代理地址 = 不使用代理（所有源直连）。</p>
        </div>
        <div class="modal-actions" style="margin-top:16px;">
          <button type="button" class="btn primary" id="proxy-save">保存</button>
        </div>
      </div>`;
    }
  };
})();
