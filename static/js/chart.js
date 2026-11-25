/* ============================================================
   轻量 SVG 图表库（零依赖，无外部 CDN）
   ------------------------------------------------------------
   本文件从原 chart.js 拆出（原文件 379 行 > 200 行硬上限）。
   职责：MiniChart 命名空间 + 公共工具（主题取色 / 数字压缩 / 刻度 /
        SVG 元素创建 / 单调平滑路径 / 容器自适应 / 空态文案）。
        各渲染器按职责分文件，统一挂在同一个 MiniChart 命名空间上：
          chart-area.js         面积/折线：入口 + 几何布局 + 网格与轴标签
          chart-area-series.js  面积/折线：序列绘制 + 生长动画
          chart-area-hover.js   面积/折线：悬浮十字线 + 提示卡
          chart-donut.js        环形占比图
          chart-hbars.js        横向条形排行
   对外接口（与拆分前完全一致）：
     MiniChart.area({...})   多序列平滑面积/折线图（自动悬浮联动 + 提示卡）
     MiniChart.donut({...})  环形占比图
     MiniChart.hbars({...})  横向条形排行
   设计要点：颜色全部取自 CSS 变量（跟随主题），尺寸随容器自适应重绘。
   ============================================================ */
'use strict';

const MiniChart = (() => {
  const NS = 'http://www.w3.org/2000/svg';

  /** 读取主题变量（带兜底） */
  function cssv(name, fb) {
    const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    return v || fb;
  }

  /** 紧凑数字：1.2亿 / 3.4万 / 1,234 / 12.5 */
  function num(n) {
    n = +n || 0;
    const a = Math.abs(n);
    if (a >= 1e8) return (n / 1e8).toFixed(1).replace(/\.0$/, '') + '亿';
    if (a >= 1e4) return (n / 1e4).toFixed(1).replace(/\.0$/, '') + '万';
    if (a >= 1000) return Math.round(n).toLocaleString();
    if (a >= 100) return String(Math.round(n));
    return String(Math.round(n * 100) / 100);
  }

  /** 取整到好看的刻度上限 */
  function niceMax(max) {
    if (!(max > 0)) return 1;
    const exp = Math.pow(10, Math.floor(Math.log10(max)));
    const f = max / exp;
    const step = f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10;
    return step * exp;
  }

  function svgEl(tag, attrs) {
    const el = document.createElementNS(NS, tag);
    for (const k in attrs) el.setAttribute(k, attrs[k]);
    return el;
  }

  /** 单调三次插值（Fritsch–Carlson）：曲线穿过每个真实点且不会过冲，
      避免"假波浪"——峰谷不会被平滑算法凭空拉高或压到网格外 */
  function smoothPath(pts) {
    if (!pts.length) return '';
    if (pts.length === 1) return `M${pts[0].x},${pts[0].y}`;
    const n = pts.length;
    const dx = [], dy = [], m = [];
    for (let i = 0; i < n - 1; i++) {
      dx[i] = pts[i + 1].x - pts[i].x;
      dy[i] = dx[i] ? (pts[i + 1].y - pts[i].y) / dx[i] : 0;
    }
    m[0] = dy[0];
    m[n - 1] = dy[n - 2];
    for (let i = 1; i < n - 1; i++) {
      if (dy[i - 1] * dy[i] <= 0) { m[i] = 0; continue; }
      const w1 = 2 * dx[i] + dx[i - 1];
      const w2 = dx[i] + 2 * dx[i - 1];
      m[i] = (w1 + w2) / (w1 / dy[i - 1] + w2 / dy[i]);
    }
    let d = `M${pts[0].x.toFixed(2)},${pts[0].y.toFixed(2)}`;
    for (let i = 0; i < n - 1; i++) {
      const h = dx[i];
      const c1x = pts[i].x + h / 3;
      const c1y = pts[i].y + (m[i] * h) / 3;
      const c2x = pts[i + 1].x - h / 3;
      const c2y = pts[i + 1].y - (m[i + 1] * h) / 3;
      d += ` C${c1x.toFixed(2)},${c1y.toFixed(2)} ${c2x.toFixed(2)},${c2y.toFixed(2)} ${pts[i + 1].x.toFixed(2)},${pts[i + 1].y.toFixed(2)}`;
    }
    return d;
  }

  /** 容器级自适应：内容变化或窗口尺寸变化后重绘 */
  function autoResize(el, render) {
    el._mcRender = render;
    if (!el._mcRo) {
      el._mcRo = new ResizeObserver(() => {
        if (el.clientWidth > 0) requestAnimationFrame(() => el._mcRender && el._mcRender());
      });
      el._mcRo.observe(el);
    }
    render();
  }

  function empty(txt) {
    return '<p class="mc-empty">' + txt + '</p>';
  }

  /** null / 空串 = 断点：既不当作 0，也不参与纵轴统计（如"无请求日"的成功率） */
  function isVal(v) {
    return v !== null && v !== undefined && v !== '' && !isNaN(+v);
  }

  // 渲染器由 chart-area*.js / chart-donut.js / chart-hbars.js 挂到本对象上；
  // 这里同时把内部工具一并导出，供它们复用（不额外引入全局变量）。
  return { num, cssv, niceMax, svgEl, smoothPath, autoResize, empty, isVal };
})();
