/* ============================================================
   旧地址兼容垫片（勿删）
   真实实现已按职责拆到 4 个文件，按依赖顺序动态插入：
   渲染模板 → 节点管理弹窗 → 异步轮询 → 主流程。
   新页面请直接引用新文件名，见 admin/proxy.html。
   ============================================================ */
(function () {
  [
    'admin-proxy-render-20261110.js',
    'admin-proxy-nodes-modal-20261110.js',
    'admin-proxy-poll-20261110.js',
    'admin-proxy-20261110.js'
  ].forEach(function (name) {
    var s = document.createElement('script');
    s.src = '/static/js/' + name;
    s.async = false; // 动态脚本按插入顺序执行，保证依赖先就绪
    document.head.appendChild(s);
  });
})();
