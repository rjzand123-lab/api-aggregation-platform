/* ============================================================
   旧地址兼容垫片（勿删）
   真实实现已按职责拆到 3 个文件，按依赖顺序动态插入：
   数据表 → 渲染/「更多」分组 → 启动与汉堡抽屉。
   新页面请直接引用新文件名，见各 HTML 的 script 块。
   ============================================================ */
(function () {
  [
    'sidebar-data-20261110.js',
    'sidebar-render-20261110.js',
    'sidebar-20261110.js'
  ].forEach(function (name) {
    var s = document.createElement('script');
    s.src = '/static/js/' + name;
    s.async = false; // 动态脚本按插入顺序执行，保证依赖先就绪
    document.head.appendChild(s);
  });
})();
