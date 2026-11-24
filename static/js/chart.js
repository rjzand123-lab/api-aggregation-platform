/* ============================================================
   轻量 SVG 图表库（零依赖，无外部 CDN）
   提供三个渲染器：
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
    const isVal = v => v !== null && v !== undefined && v !== '' && !isNaN(+v);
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
      const W = Math.max(280, el.clientWidth || 640);
      const pad = { t: 18, r: 14, b: 30, l: 52 };
      const cw = W - pad.l - pad.r;
      const ch = H - pad.t - pad.b;
      const n = labels.length;
      const stepX = n > 1 ? cw / (n - 1) : 0;
      const X = i => pad.l + stepX * i;

      // 纵轴区间：默认从 0 起（数量级诚实）；传 min/max 时按真实区间放大细节
      const rawMax = Math.max(...allVals);
      let yMin = o.min != null ? +o.min : 0;
      let yMax = o.max != null ? +o.max : niceMax(rawMax);
      if (yMax <= yMin) yMax = yMin + 1;
      const clamp = v => Math.min(yMax, Math.max(yMin, +v || 0));
      const Y = v => pad.t + ch - ((clamp(v) - yMin) / (yMax - yMin)) * ch;
      const tick = i => yMin + ((yMax - yMin) * i) / 4;

      el.innerHTML = '';
      const svg = svgEl('svg', { width: W, height: H, viewBox: `0 0 ${W} ${H}`, class: 'mc-svg', role: 'img' });
      const defs = svgEl('defs', {});
      const grid = cssv('--line-soft', '#1a2331');
      const faint = cssv('--ink-faint', '#5c6a7e');

      // 4 条横向网格 + 纵轴刻度（跟随真实区间）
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

      // 每个序列：断点分段 + 渐变填充 + 单调平滑线 + 真实数据点
      const animLines = [], animAreas = [], animDots = [];
      series.forEach((s, si) => {
        const color = colorOf(s);
        const vals = (s.values || []);
        const ptsAll = vals.map((v, i) => isVal(v) ? { i, x: X(i), y: Y(+v) } : null);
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

        const baseY = pad.t + ch;
        segs.forEach(seg => {
          if (seg.length < 2) return;
          const line = smoothPath(seg);
          // 纵轴从 0 起才画面积：截断区间画面积会暗示不存在的 0 基线
          if (yMin === 0) {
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
      svg.appendChild(defs);

      // 横轴标签（7 天内全显示）
      labels.forEach((lb, i) => {
        const t = svgEl('text', {
          x: X(i), y: H - 8, 'text-anchor': 'middle',
          fill: faint, 'font-size': 10.5, 'font-family': 'var(--mono)',
        });
        t.textContent = lb;
        svg.appendChild(t);
      });

      // 悬浮层：十字虚线 + 高亮点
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

      const hit = svgEl('rect', { x: pad.l, y: pad.t, width: cw, height: ch, fill: 'transparent' });
      svg.appendChild(hit);
      el.appendChild(svg);

      // 生长动画：线从左到右画出、面积淡入、数据点依次浮现（只在首帧播放）
      if (animate) {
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
        tip.innerHTML = '<div class="mc-tip-t">' + labels[idx] + '</div>' +
          series.map(s => {
            const v = (s.values || [])[idx];
            return '<div class="mc-tip-r"><i style="background:' + colorOf(s) + '"></i>' +
              '<span>' + (s.name || '') + '</span><b>' + (isVal(v) ? yFmt(+v) : '—') + '</b></div>';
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
    };

    autoResize(el, render);
  }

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
        '<div class="mc-bar-track"><i style="width:' + w + '%;background:linear-gradient(90deg,' + color + ',' + color + '99)"></i></div>' +
        '</div>';
    }).join('');
  }

  return { area, donut, hbars, num, cssv };
})();
