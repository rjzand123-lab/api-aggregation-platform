/* 管理端·调度与会话（嵌入系统设置页「调度与会话」标签）：调度配置/熔断/健康/审计/会话绑定/请求日志六个区块。 */
'use strict';

window.AdminDispatch = (() => {
  let tabBind = null;
  let mounted = false;

  const ready = () => !!(window.DispatchRender && window.DispatchConfig && window.DispatchCircuit
    && window.DispatchAudit && window.DispatchSession && window.AdminTabs);

  function html() {
    if (!ready()) {
      return '<div id="dc-embed"><div class="alert err">调度会话资源加载不完整，请强制刷新（Ctrl+Shift+R）后重试</div></div>';
    }
    const tabs = AdminTabs.build([
      { id: 'config', label: '调度配置', html: '<div id="dc-host"><div class="loading">加载中…</div></div>' },
      { id: 'circuit', label: '熔断状态', html: '<div id="cb-host"><div class="loading">加载中…</div></div>' },
      { id: 'health', label: '健康状态', html: '<div id="hc-host"></div>' },
      { id: 'audit', label: '调度审计', html: '<div id="ad-host"></div>' },
      { id: 'session', label: '会话绑定', html: '<div id="sb-host"></div>' },
      { id: 'logs', label: '请求日志', html: '<div id="lg-host"></div>' },
    ]);
    tabBind = tabs.bind;
    return '<div id="dc-embed">'
      + '<div class="mo-intro"><h3>这页是干什么的</h3>'
      + '<p>阶段 4 的<b>调度引擎</b>运维区：配置请求该选哪个渠道/账号、看熔断与主动健康检查状态、'
      + '回查每次调度的决策依据，以及按会话追踪绑定关系和请求日志。</p>'
      + '<ul>'
      + '<li><b>调度配置</b>：引擎开关、默认调度策略、权重来源、熔断阈值、健康检查间隔等（保存后立即生效）。</li>'
      + '<li><b>熔断状态</b>：查看哪些供应商/渠道/账号被熔断，可手动恢复；<b>健康状态</b>：查单个渠道或账号最近一次主动探测结果。</li>'
      + '<li><b>调度审计</b>：按请求/模型/时间查调度的候选、排除原因与最终选择；<b>会话绑定</b>：同会话固定走同一渠道的绑定记录。</li>'
      + '<li><b>请求日志</b>：按会话 ID 或调度决策 ID 查对应的请求结果与耗时。</li>'
      + '</ul></div>'
      + tabs.html + '</div>';
  }

  function mount(host) {
    if (!ready() || !host || mounted) return;
    const embed = host.querySelector('#dc-embed');
    if (!embed) return;
    mounted = true;
    if (tabBind) { tabBind(host); tabBind = null; }
    window.DispatchConfig.mount(host.querySelector('#dc-host'));
    window.DispatchCircuit.mountCircuit(host.querySelector('#cb-host'));
    window.DispatchCircuit.mountHealth(host.querySelector('#hc-host'));
    window.DispatchAudit.mount(host.querySelector('#ad-host'));
    window.DispatchSession.mountBindings(host.querySelector('#sb-host'));
    window.DispatchSession.mountLogs(host.querySelector('#lg-host'));
  }

  return { html, mount };
})();
