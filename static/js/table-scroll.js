/* ============================================================
   通用 · 表格横向滚动容器（窄屏 / 手机）
   职责：把页面里「直接放在卡片内的表格」自动包进一个可横向滚动的容器，
         使表格内容在窄屏下不再撑破卡片背景，而是在卡片**内部**滚动。

   为什么需要：表格的最小内容宽由表头（th 带 white-space:nowrap）与单元格
   内容共同决定。窗口比它窄时，<table> 会直接溢出父元素边界——而背景/圆角/
   边框都是画在卡片上的，于是出现「背景只有一小块，右边表格裸奔」的现象。
   内容必须落进一个「高度与宽度都由父容器约束」的盒子，滚动发生在盒子内部。

   为什么用自动包装而不是逐个改模板：表格散落在十几个渲染函数里（源列表、
   密钥、日志、用户、账单…），逐个加 wrapper 容易漏、且以后新加表格还会再犯。
   这里用 MutationObserver 统一兜底，对静态渲染与动态渲染（含弹窗内表格）都生效。

   不去动的地方：
     - 已有 .table-scroll 祖先的表格（幂等，避免重复包装）
     - 带 .no-scroll 标记的表格（需要特殊布局时显式退出）
     - 弹窗内部表格同样包装（弹窗正文自己纵向滚动，横向交给本容器）
   依赖：无（纯 DOM，脚本加载即生效）
   ============================================================ */
'use strict';

(function () {
  const WRAP_CLASS = 'table-scroll';

  /** 给一个表格套上横向滚动容器（已套过则跳过） */
  function wrap(table) {
    if (!table || table.closest('.' + WRAP_CLASS)) return;
    if (table.classList.contains('no-scroll')) return;
    const parent = table.parentNode;
    if (!parent) return;
    // 只处理「表格是块级直接子元素」的常规情况；表格若被 td/tbody 等
    // 表格结构包着（嵌套表格），包装会破坏布局，直接跳过。
    const ptag = parent.nodeName;
    if (ptag === 'TD' || ptag === 'TH' || ptag === 'TR' || ptag === 'TBODY' || ptag === 'THEAD') return;

    const box = document.createElement('div');
    box.className = WRAP_CLASS;
    parent.insertBefore(box, table);
    box.appendChild(table);
  }

  /** 扫描整棵子树 */
  function scan(root) {
    if (!root || root.nodeType !== 1) return;
    if (root.nodeName === 'TABLE') { wrap(root); return; }
    root.querySelectorAll('table').forEach(wrap);
  }

  function start() {
    scan(document.body);
    // 页面渲染是异步的（Api.call 回来才 innerHTML），必须持续观察新增节点
    const mo = new MutationObserver(muts => {
      for (const m of muts) {
        for (const n of m.addedNodes) {
          if (n.nodeType === 1) scan(n);
        }
      }
    });
    mo.observe(document.body, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start);
  } else {
    start();
  }
})();
