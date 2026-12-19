/* ============================================================
   轻量 SVG 图表库 · 面积/折线图（悬浮十字线 + 提示卡）
   ------------------------------------------------------------
   本文件从原 chart.js 拆出（原文件 379 行 > 200 行硬上限）。
   原 area() 单函数约 226 行，按职责拆成三份：
     chart-area.js        入口校验、坐标几何、网格、横轴标签、组装
     chart-area-series.js 序列绘制 + 生长动画
     chart-area-hover.js  悬浮十字线 + 提示卡（本文件）
   依赖：chart.js（MiniChart 工具函数）
   ============================================================ */
'use strict';

(function () {
  const { svgEl, cssv, isVal } = MiniChart;

  /**
   * 悬浮层：十字虚线 + 各序列高亮点 + 提示卡。
   * @param {object} ctx {el, svg, o, geo, series, colorOf, yFmt}
   */
  function areaHover(ctx) {
    const { el, svg, o, geo, series, colorOf, yFmt } = ctx;
    const { pad, W, n, stepX, X, Y, ch } = geo;
    const faint = cssv('--ink-faint', '#5c6a7e');
    const labels = geo.labels;

    const hoverLine = svgEl('line', {
      x1: 0, y1: pad.t, x2: 0, y2: pad.t + ch,
      stroke: faint, 'stroke-width': 1, 'stroke-dasharray': '3 4', opacity: 0,
    });
    svg.appendChild(hoverLine);
    const hoverDots = series.map(s => {
      const c = svgEl('circle', { r: 4, fill: colorOf(s), stroke: cssv('--panel', '#121824'), 'stroke-width': 2, opacity: 0 });
      svg.appendChild(c);
      return c;
    });

    const hit = svgEl('rect', { x: pad.l, y: pad.t, width: geo.cw, height: ch, fill: 'transparent' });
    svg.appendChild(hit);

    const tip = document.createElement('div');
    tip.className = 'mc-tip';
    tip.hidden = true;
    el.appendChild(tip);

    const show = ev => {
      const rect = svg.getBoundingClientRect();
      const relX = ev.clientX - rect.left;
      const idx = Math.max(0, Math.min(n - 1, Math.round((relX - pad.l) / (stepX || 1))));
      hoverLine.setAttribute('x1', X(idx));
      hoverLine.setAttribute('x2', X(idx));
      hoverLine.setAttribute('opacity', .8);
      series.forEach((s, si) => {
        const v = (s.values || [])[idx];
        if (!isVal(v)) { hoverDots[si].setAttribute('opacity', 0); return; }
        hoverDots[si].setAttribute('cx', X(idx));
        hoverDots[si].setAttribute('cy', Y(+v));
        hoverDots[si].setAttribute('opacity', 1);
      });
      // 附加明细（可选）：由调用方按当前索引返回一段 HTML，追加在系列数值之后。
      // 用于「悬停展示用户×模型 token」这类与 series 无关的补充信息
      // （series 只能表达「一条线一个数值」，装不下二维明细）。
      // 调用方负责转义：这里直接拼进 innerHTML，不可信内容必须自己 T() 过。
      let extra = '';
      if (typeof o.extraTip === 'function') {
        try { extra = o.extraTip(idx) || ''; } catch (e) { extra = ''; }
      }
      tip.innerHTML = '<div class="mc-tip-t">' + App.esc(labels[idx]) + '</div>' +
        series.map(s => {
          const v = (s.values || [])[idx];
          return '<div class="mc-tip-r"><i style="background:' + colorOf(s) + '"></i>' +
            '<span>' + App.esc(s.name || '') + '</span><b>' + (isVal(v) ? yFmt(+v) : '—') + '</b></div>';
        }).join('') + extra;
      tip.hidden = false;
      const tw = tip.offsetWidth || 150;
      let left = X(idx) + 14;
      if (left + tw > W - 4) left = X(idx) - tw - 14;
      tip.style.left = Math.max(4, left) + 'px';
      tip.style.top = Math.max(4, pad.t - 6) + 'px';
    };
    hit.addEventListener('mousemove', show);
    hit.addEventListener('mouseleave', () => {
      tip.hidden = true;
      hoverLine.setAttribute('opacity', 0);
      hoverDots.forEach(d => d.setAttribute('opacity', 0));
    });
  }

  MiniChart.areaHover = areaHover;
})();
