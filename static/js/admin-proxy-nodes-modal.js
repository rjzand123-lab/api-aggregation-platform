/* ============================================================
   管理后台 · 代理设置（admin/proxy.html）· 节点管理弹窗
   职责：打开「节点管理」弹窗壳，并延迟挂载 window.ProxyNodes。
   关联：被 admin-proxy-20261110.js 的 #open-nodes-modal 点击调用；
        ProxyNodes 实现见 admin-proxy-nodes.js。
   ============================================================ */
'use strict';

(function () {
  function open() {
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
  }

  window.ProxyNodesModal = { open: open };
})();
