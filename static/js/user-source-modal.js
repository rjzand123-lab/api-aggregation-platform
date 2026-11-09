/* ============================================================
   旧地址兼容垫片（勿删）
   真实实现已按职责拆到 3 个文件，按依赖顺序动态插入：
   表单模板 → 模型列表渲染 → 弹窗主流程。
   新页面请直接引用新文件名，见 user/sources.html。
   ============================================================ */
(function () {
  [
    'user-source-modal-form-20261110.js',
    'user-source-modal-models-20261110.js',
    'user-source-modal-20261110.js'
  ].forEach(function (name) {
    var s = document.createElement('script');
    s.src = '/static/js/' + name;
    s.async = false; // 动态脚本按插入顺序执行，保证依赖先就绪
    document.head.appendChild(s);
  });
})();
