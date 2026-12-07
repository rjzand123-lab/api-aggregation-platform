/* ============================================================
   轻量 SVG 图表库 · 横向条形排行
   ------------------------------------------------------------
   本文件从原 chart.js 拆出（原文件 379 行 > 200 行硬上限）。
   依赖：chart.js（MiniChart 命名空间与 cssv/num/empty）
   ============================================================ */
'use strict';

(function () {
  const { cssv, num, empty } = MiniChart;

  /* ---------------- 横向条形排行 ---------------- */
  /** @param {object} o {el, items:[{label, value, sub, color}], fmt} */
  function hbars(o) {
    const items = (o.items || []).filter(i => i);
    if (!items.length) { o.el.innerHTML = empty(o.emptyText || '暂无数据'); return; }
    const max = Math.max(1, ...items.map(i => +i.value || 0));
    const fmt = o.fmt || num;
    o.el.innerHTML = items.map((it, i) => {
      const w = Math.max(2, ((+it.value || 0) / max) * 100);
      const color = it.color || cssv('--amber', '#f0b45b');
      return '<div class="mc-bar">' +
        '<div class="mc-bar-top"><span class="mc-bar-l" title="' + String(it.label || '') + '">' + (it.label || '') + '</span>' +
        '<span class="mc-bar-v">' + fmt(it.value) + (it.sub ? '<em>' + it.sub + '</em>' : '') + '</span></div>' +
        // 宽度走 --bar-pct + CSS transform: scaleX()，不写内联 width（过渡 width 触发重排）
        '<div class="mc-bar-track"><i style="--bar-pct:' + (w / 100).toFixed(4) + ';background:linear-gradient(90deg,' + color + ',' + color + '99)"></i></div>' +
        '</div>';
    }).join('');
  }

  MiniChart.hbars = hbars;
})();
