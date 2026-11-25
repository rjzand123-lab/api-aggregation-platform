/* ============================================================
   轻量 SVG 图表库 · 面积/折线图（入口 + 坐标几何 + 网格与轴标签）
   ------------------------------------------------------------
   本文件从原 chart.js 拆出（原文件 379 行 > 200 行硬上限）。
   原 area() 单函数约 226 行，按职责拆成三份，全部挂在 MiniChart 命名空间：
     chart-area.js        入口校验、坐标几何、网格、横轴标签、组装（本文件）
     chart-area-series.js 序列绘制（断点分段/渐变/平滑线/数据点）+ 生长动画
     chart-area-hover.js  悬浮十字线 + 提示卡
   依赖：chart.js（MiniChart 的工具函数与命名空间）
   ============================================================ */
'use strict';

(function () {
  const { niceMax, svgEl, cssv, num, autoResize, empty, isVal } = MiniChart;

  /* ---------------- 平滑面积/折线图 ---------------- */
  /**
   * @param {object} o
   * @param {Element} o.el        容器
   * @param {string[]} o.labels   横轴标签
   * @param {Array} o.series      [{name,color,values:[]}]
   * @param {number} [o.height]   高度（默认 220）
   * @param {function} [o.yFmt]   纵轴/提示数值格式化
   */
  function area(o) {
    const el = o.el;
    const labels = o.labels || [];
    const series = (o.series || []).filter(s => s);
    const H = o.height || 220;
    const yFmt = o.yFmt || num;
    // null / 空串 = 断点：既不当作 0，也不参与纵轴统计（如"无请求日"的成功率）
    const allVals = series.reduce((a, s) => a.concat((s.values || []).filter(isVal).map(Number)), []);
    if (!labels.length || !allVals.length) {
      el.innerHTML = empty(o.emptyText || '该范围暂无数据');
      return;
    }
    const colorOf = s => s.color || cssv('--amber', '#f0b45b');

    let firstRender = true;
    const render = () => {
      const animate = firstRender && o.animate !== false;
      firstRender = false;

      const geo = layout(el, labels, H, o, allVals);
      el.innerHTML = '';

      const svg = svgEl('svg', {
        width: geo.W, height: H, viewBox: `0 0 ${geo.W} ${H}`, class: 'mc-svg', role: 'img',
      });
      const defs = svgEl('defs', {});
      drawGrid(svg, geo, yFmt);
      // 每个序列：断点分段 + 渐变填充 + 单调平滑线 + 真实数据点
      const anim = MiniChart.areaSeries(svg, geo, series, colorOf, defs);
      svg.appendChild(defs);
      drawXLabels(svg, geo, H);
      el.appendChild(svg);
      // 悬浮层：十字虚线 + 高亮点（含提示卡）；挂在 svg 之上，故在 append 之后调用
      MiniChart.areaHover({ el, svg, o, geo, series, colorOf, yFmt });
      // 生长动画：线从左到右画出、面积淡入、数据点依次浮现（只在首帧播放）
      MiniChart.areaAnimate(anim, animate);
    };

    autoResize(el, render);
  }

  /**
   * 计算坐标几何（纯计算，不碰 DOM）。
   * 纵轴区间：默认从 0 起（数量级诚实）；传 min/max 时按真实区间放大细节。
   */
  function layout(el, labels, H, o, allVals) {
    const W = Math.max(280, el.clientWidth || 640);
    const pad = { t: 18, r: 14, b: 30, l: 52 };
    const cw = W - pad.l - pad.r;
    const ch = H - pad.t - pad.b;
    const n = labels.length;
    const stepX = n > 1 ? cw / (n - 1) : 0;
    const X = i => pad.l + stepX * i;

    const rawMax = Math.max(...allVals);
    const yMin = o.min != null ? +o.min : 0;
    let yMax = o.max != null ? +o.max : niceMax(rawMax);
    if (yMax <= yMin) yMax = yMin + 1;
    const clamp = v => Math.min(yMax, Math.max(yMin, +v || 0));
    const Y = v => pad.t + ch - ((clamp(v) - yMin) / (yMax - yMin)) * ch;
    const tick = i => yMin + ((yMax - yMin) * i) / 4;

    return { W, H, pad, cw, ch, n, stepX, X, Y, yMin, yMax, tick, labels, baseY: pad.t + ch };
  }

  /** 4 条横向网格 + 纵轴刻度（跟随真实区间） */
  function drawGrid(svg, geo, yFmt) {
    const { pad, W, ch, tick } = geo;
    const grid = cssv('--line-soft', '#1a2331');
    const faint = cssv('--ink-faint', '#5c6a7e');
    for (let i = 0; i <= 4; i++) {
      const y = pad.t + ch - (ch * i) / 4;
      svg.appendChild(svgEl('line', {
        x1: pad.l, y1: y, x2: W - pad.r, y2: y,
        stroke: grid, 'stroke-width': 1, 'stroke-dasharray': i === 0 ? '' : '3 5', opacity: i === 0 ? .9 : .45,
      }));
      const t = svgEl('text', {
        x: pad.l - 10, y: y + 4, 'text-anchor': 'end',
        fill: faint, 'font-size': 10.5, 'font-family': 'var(--mono)',
      });
      t.textContent = yFmt(tick(i));
      svg.appendChild(t);
    }
  }

  /** 横轴标签（7 天内全显示） */
  function drawXLabels(svg, geo, H) {
    const faint = cssv('--ink-faint', '#5c6a7e');
    geo.labels.forEach((lb, i) => {
      const t = svgEl('text', {
        x: geo.X(i), y: H - 8, 'text-anchor': 'middle',
        fill: faint, 'font-size': 10.5, 'font-family': 'var(--mono)',
      });
      t.textContent = lb;
      svg.appendChild(t);
    });
  }

  MiniChart.area = area;
})();
