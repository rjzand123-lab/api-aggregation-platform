/* 请求日志：单元格「点一下展开」。
 * 表格重绘后量 scrollWidth > clientWidth 才标记 is-clipped，点击切换 is-open；
 * 用事件委托（容器绑一次），避免翻页重绘后监听累积。
 */
'use strict';
{
  const SEL = '.log-table td';

  /** 标记哪些单元格真的被截断了（只有它们才该显示「可点开」） */
  function markClipped(root) {
    if (!root) return;
    root.querySelectorAll(SEL).forEach(td => {
      // 已展开的先还原，否则展开状态会被当成「没截断」
      if (td.classList.contains('is-open')) return;
      const clipped = td.scrollWidth > td.clientWidth + 1 || td.scrollHeight > td.clientHeight + 1;
      td.classList.toggle('is-clipped', clipped);
    });
  }

  /** 绑定一次委托：点可截断单元格 = 展开/收起 */
  function bind(root) {
    if (!root || root.dataset.zoomBound === '1') return;
    root.dataset.zoomBound = '1';
    root.addEventListener('click', ev => {
      const td = ev.target.closest(SEL);
      if (!td || !td.classList.contains('is-clipped')) return;
      // 单元格里的链接/按钮保留原行为（会话「只看」、查看请求等）
      if (ev.target.closest('a,button,details,summary,input,select')) return;
      td.classList.toggle('is-open');
    });
  }

  /** 表格重绘后调用：重新计算截断状态并（首次）绑定委托 */
  function refresh(root) {
    bind(root);
    // 等一帧：刚插入的 DOM 还没布局，直接量 scrollWidth 恒为 0
    requestAnimationFrame(() => markClipped(root));
  }

  window.LogsCellZoom = { refresh, markClipped };
  // 窗口尺寸变化会改变截断状态（全屏 ↔ 半屏），重算一次
  window.addEventListener('resize', () => {
    const t = document.querySelector('.log-table');
    if (t) markClipped(t);
  });
}