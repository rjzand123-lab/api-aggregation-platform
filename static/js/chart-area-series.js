/* ============================================================
   轻量 SVG 图表库 · 面积/折线图（序列绘制 + 生长动画）
   ------------------------------------------------------------
   本文件从原 chart.js 拆出（原文件 379 行 > 200 行硬上限）。
   原 area() 单函数约 226 行，按职责拆成三份：
     chart-area.js        入口校验、坐标几何、网格、横轴标签、组装
     chart-area-series.js 序列绘制（断点分段/渐变/平滑线/数据点）+ 生长动画（本文件）
     chart-area-hover.js  悬浮十字线 + 提示卡
   依赖：chart.js（MiniChart 工具函数）
   ============================================================ */
'use strict';

(function () {
  const { svgEl, cssv, smoothPath, isVal } = MiniChart;

  /**
   * 绘制全部序列：断点分段 + 渐变填充 + 单调平滑线 + 真实数据点。
   * @returns {{lines:Element[], areas:Element[], dots:Element[]}} 供生长动画使用
   */
  function areaSeries(svg, geo, series, colorOf, defs) {
    const animLines = [], animAreas = [], animDots = [];

    series.forEach((s, si) => {
      const color = colorOf(s);
      const vals = (s.values || []);      const ptsAll = vals.map((v, i) => isVal(v) ? { i, x: geo.X(i), y: geo.Y(+v) } : null);
      const pts = ptsAll.filter(Boolean);
      // 连续段：缺失值处断开，不跨空白连线伪造趋势
      const segs = [];
      let cur = [];
      pts.forEach(pt => {
        if (cur.length && pt.i === cur[cur.length - 1].i + 1) cur.push(pt);
        else { if (cur.length) segs.push(cur); cur = [pt]; }
      });
      if (cur.length) segs.push(cur);

      const gid = 'mcg-' + si + '-' + Math.random().toString(36).slice(2, 7);
      const grad = svgEl('linearGradient', { id: gid, x1: '0', y1: '0', x2: '0', y2: '1' });
      grad.appendChild(svgEl('stop', { offset: '0%', 'stop-color': color, 'stop-opacity': .30 }));
      grad.appendChild(svgEl('stop', { offset: '100%', 'stop-color': color, 'stop-opacity': .02 }));
      defs.appendChild(grad);

      const baseY = geo.pad.t + geo.ch;
      segs.forEach(seg => {
        if (seg.length < 2) return;
        const line = smoothPath(seg);
        // 纵轴从 0 起才画面积：截断区间画面积会暗示不存在的 0 基线
        if (geo.yMin === 0) {
          const areaEl = svgEl('path', {
            d: `${line} L${seg[seg.length - 1].x.toFixed(2)},${baseY} L${seg[0].x.toFixed(2)},${baseY} Z`,
            fill: `url(#${gid})`, stroke: 'none',
          });
          svg.appendChild(areaEl);
          animAreas.push(areaEl);
        }
        const lineEl = svgEl('path', {
          d: line, fill: 'none', stroke: color, 'stroke-width': 2.2,
          'stroke-linecap': 'round', 'stroke-linejoin': 'round',
        });
        svg.appendChild(lineEl);
        animLines.push(lineEl);
      });
      pts.forEach(pt => {
        const c = svgEl('circle', {
          cx: pt.x, cy: pt.y, r: series.length > 1 ? 2.4 : 2.8,
          fill: cssv('--panel', '#121824'), stroke: color, 'stroke-width': 1.8,
        });
        svg.appendChild(c);
        animDots.push(c);
      });
    });

    return { lines: animLines, areas: animAreas, dots: animDots };
  }

  /** 生长动画：线从左到右画出、面积淡入、数据点依次浮现（只在首帧播放） */
  function areaAnimate(anim, animate) {
    if (!animate) return;
    const { lines: animLines, areas: animAreas, dots: animDots } = anim;
    animAreas.forEach(a => { a.style.opacity = '0'; });
    animDots.forEach(d => { d.style.opacity = '0'; });
    requestAnimationFrame(() => {
      animAreas.forEach(a => {
        a.style.transition = 'opacity .5s ease';
        a.style.opacity = '1';
      });
      animLines.forEach(p => {
        if (typeof p.getTotalLength !== 'function') return;
        const L = p.getTotalLength();
        if (!L) return;
        p.style.strokeDasharray = L;
        p.style.strokeDashoffset = L;
      });
      requestAnimationFrame(() => {
        animLines.forEach(p => {
          if (!p.style.strokeDasharray) return;
          p.style.transition = 'stroke-dashoffset .62s cubic-bezier(.22,1,.36,1)';
          p.style.strokeDashoffset = '0';
        });
        animDots.forEach((d, i) => {
          d.style.transition = 'opacity .3s ease ' + (0.28 + i * 0.025) + 's';
          d.style.opacity = '1';
        });
      });
    });
  }

  MiniChart.areaSeries = areaSeries;
  MiniChart.areaAnimate = areaAnimate;
})();
