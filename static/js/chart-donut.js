/* ============================================================
   轻量 SVG 图表库 · 环形占比图
   ------------------------------------------------------------
   本文件从原 chart.js 拆出（原文件 379 行 > 200 行硬上限）。
   依赖：chart.js（MiniChart 命名空间与 svgEl/cssv）
   ============================================================ */
'use strict';

(function () {
  const { svgEl, cssv } = MiniChart;

  /* ---------------- 环形占比图 ---------------- */
  /** @param {object} o {el, pct, size, big, sub, color, track} */
  function donut(o) {
    const el = o.el;
    const pct = Math.max(0, Math.min(100, +o.pct || 0));
    const size = o.size || 168;
    const stroke = o.stroke || 13;
    const r = (size - stroke) / 2;
    const c = 2 * Math.PI * r;
    const color = o.color || cssv('--ok', '#4fd69a');
    const track = o.track || cssv('--line-soft', '#1a2331');
    const big = o.big != null ? o.big : pct + '%';
    const sub = o.sub || '';

    el.innerHTML = '';
    const svg = svgEl('svg', { width: size, height: size, viewBox: `0 0 ${size} ${size}`, class: 'mc-donut', role: 'img' });
    svg.appendChild(svgEl('circle', {
      cx: size / 2, cy: size / 2, r, fill: 'none', stroke: track, 'stroke-width': stroke,
    }));
    const arc = svgEl('circle', {
      cx: size / 2, cy: size / 2, r, fill: 'none', stroke: color, 'stroke-width': stroke,
      'stroke-linecap': 'round', 'stroke-dasharray': c, class: 'mc-donut-arc',
    });
    // 初始 0 值（整圈都不可见），下一帧再过渡到真实占比 → 从 0 扫出的动画
    arc.style.strokeDashoffset = String(c);
    arc.setAttribute('transform', `rotate(-90 ${size / 2} ${size / 2})`);
    svg.appendChild(arc);
    el.appendChild(svg);
    // 强制一次布局，确保初始 0 值已被浏览器采纳，transition 才会真正生效
    void arc.getBoundingClientRect();
    requestAnimationFrame(() => {
      arc.style.transition = 'stroke-dashoffset .85s cubic-bezier(.22,1,.36,1)';
      arc.style.strokeDashoffset = String(c * (1 - pct / 100));
    });

    const mid = document.createElement('div');
    mid.className = 'mc-donut-mid';
    mid.innerHTML = '<b>' + big + '</b>' + (sub ? '<span>' + sub + '</span>' : '');
    el.appendChild(mid);
  }

  MiniChart.donut = donut;
})();
