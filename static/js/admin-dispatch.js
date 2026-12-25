/* 管理端·调度与会话页面入口：登录校验、标签装配与各区块挂载（yqapi/dispatch.html）。 */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const ready = window.DispatchRender && window.DispatchConfig && window.DispatchCircuit
    && window.DispatchAudit && window.DispatchSession && window.AdminTabs;
  if (!ready) {
    view.innerHTML = '<div class="alert err">页面资源加载不完整，请强制刷新（Ctrl+Shift+R）后重试</div>';
    return;
  }
  const tabs = AdminTabs.build([
    { id: 'config', label: '调度配置', html: '<div id="dc-host"><div class="loading">加载中…</div></div>' },
    { id: 'circuit', label: '熔断状态', html: '<div id="cb-host"><div class="loading">加载中…</div></div>' },
    { id: 'health', label: '健康状态', html: '<div id="hc-host"></div>' },
    { id: 'audit', label: '调度审计', html: '<div id="ad-host"></div>' },
    { id: 'session', label: '会话绑定', html: '<div id="sb-host"></div>' },
    { id: 'logs', label: '请求日志', html: '<div id="lg-host"></div>' },
  ]);
  view.innerHTML = '<div class="view-head"><h2>调度与会话</h2>'
    + '<p class="hint" style="margin:4px 0 0;">调度策略与熔断配置、熔断/健康状态、调度审计与会话绑定及请求日志查询。</p></div>'
    + tabs.html;
  tabs.bind();
  window.DispatchConfig.mount(document.getElementById('dc-host'));
  window.DispatchCircuit.mountCircuit(document.getElementById('cb-host'));
  window.DispatchCircuit.mountHealth(document.getElementById('hc-host'));
  window.DispatchAudit.mount(document.getElementById('ad-host'));
  window.DispatchSession.mountBindings(document.getElementById('sb-host'));
  window.DispatchSession.mountLogs(document.getElementById('lg-host'));
})();
