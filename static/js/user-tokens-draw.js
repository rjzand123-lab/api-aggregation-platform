/* Token 用量 · Canvas 柱状图绘制 */
'use strict';
{
  function hexToRgba(hex, a) {
    if (hex.startsWith('#')) {
      const r = parseInt(hex.slice(1, 3), 16);
      const g = parseInt(hex.slice(3, 5), 16);
      const b = parseInt(hex.slice(5, 7), 16);
      return 'rgba(' + r + ',' + g + ',' + b + ',' + a + ')';
    }
    return hex;
  }

  function doDraw(ctx) {
    const { canvas, wrap, current, cssColor } = ctx;
    const dim = ctx.dim || 'token';
    const cAmber = cssColor('--amber', '#f0b45b');
    const cOk = cssColor('--ok', '#4fd69a');
    const cRed = cssColor('--red', '#e0685f');
    const cTeal = cssColor('--teal', '#4aa8ff');
    const cFaint = cssColor('--ink-faint', '#8b98ab');
    const cLine = cssColor('--line-soft', '#1a2331');

    const data = current();
    const val = x => (dim === 'money' ? x.cost : x.total);
    const any = data.some(x => val(x) > 0);
    if (!any) {
      wrap.innerHTML = '<p class="empty">' + (dim === 'money' ? '该范围暂无消费记录' : '该范围暂无用量记录') + '</p>';
      return;
    }

    const dpr = window.devicePixelRatio || 1;
    const W = wrap.clientWidth;
    const H = 240;
    canvas.width = W * dpr; canvas.height = H * dpr;
    canvas.style.width = W + 'px'; canvas.style.height = H + 'px';
    const c = canvas.getContext('2d');
    c.setTransform(dpr, 0, 0, dpr, 0, 0);
    c.clearRect(0, 0, W, H);

    const pad = { t: 18, r: 14, b: 30, l: 54 };
    const cw = W - pad.l - pad.r;
    const ch = H - pad.t - pad.b;
    const max = Math.max(1, ...data.map(val));
    const maxRounded = dim === 'money' ? max : Math.ceil(max / 10) * 10;
    const fmtTick = dim === 'money' ? ctx.fmtMoney : ctx.fmtTok;

    // Y 网格 + 刻度
    c.font = '10px ' + getComputedStyle(document.body).fontFamily;
    c.textAlign = 'right'; c.textBaseline = 'middle';
    for (let i = 0; i <= 4; i++) {
      const v = maxRounded * i / 4;
      const y = pad.t + ch - ch * i / 4;
      c.strokeStyle = cLine; c.globalAlpha = 0.3;
      c.beginPath(); c.moveTo(pad.l, y); c.lineTo(W - pad.r, y); c.stroke();
      c.globalAlpha = 1; c.fillStyle = cFaint;
      c.fillText(fmtTick(v), pad.l - 7, y);
    }

    const stepX = Math.max(1, Math.ceil(data.length / 8));
    const slot = cw / data.length;
    const barW = Math.max(6, Math.min(26, slot * 0.55));
    c.fillStyle = cFaint; c.textAlign = 'center'; c.textBaseline = 'top';
    data.forEach((x, i) => {
      const cx = pad.l + slot * i + slot / 2;
      const yTop = pad.t + ch;
      const zero = val(x) === 0;
      if (dim === 'money') {
        const yM = pad.t + ch - ch * (x.cost / maxRounded);
        c.fillStyle = zero ? hexToRgba(cTeal, 0.08) : hexToRgba(cTeal, 0.9);
        c.fillRect(cx - barW / 2, yM, barW, yTop - yM);
      } else {
        const yU = pad.t + ch - ch * (x.uncached / maxRounded);
        const yC = pad.t + ch - ch * ((x.uncached + x.cached) / maxRounded);
        const yT = pad.t + ch - ch * (x.total / maxRounded);
        c.fillStyle = zero ? hexToRgba(cRed, 0.08) : hexToRgba(cRed, 0.9);
        c.fillRect(cx - barW / 2, yU, barW, yTop - yU);
        c.fillStyle = zero ? hexToRgba(cOk, 0.08) : hexToRgba(cOk, 0.9);
        c.fillRect(cx - barW / 2, yC, barW, yU - yC);
        c.fillStyle = zero ? hexToRgba(cAmber, 0.08) : hexToRgba(cAmber, 0.9);
        const yOut = Math.min(yTop, yC);
        if (x.completion > 0) c.fillRect(cx - barW / 2, yT, barW, yOut - yT);
      }
      if (i % stepX === 0) c.fillText(x.label, cx, pad.t + ch + 6);
    });

    // hover 指示
    if (ctx.hoverIdx !== null && !wrap.querySelector('.empty') && ctx.hoverIdx < data.length) {
      const x = data[ctx.hoverIdx];
      if (val(x) > 0) {
        const cx = pad.l + slot * ctx.hoverIdx + slot / 2;
        const yT = pad.t + ch - ch * (val(x) / maxRounded);
        c.strokeStyle = cFaint; c.globalAlpha = 0.5; c.lineWidth = 1; c.setLineDash([3, 3]);
        c.beginPath(); c.moveTo(cx, pad.t); c.lineTo(cx, pad.t + ch); c.stroke();
        c.setLineDash([]); c.globalAlpha = 1;
        c.beginPath(); c.arc(cx, yT, 4, 0, Math.PI * 2);
        c.fillStyle = cAmber; c.fill();
        c.strokeStyle = '#fff'; c.lineWidth = 2; c.stroke();
      }
    }
  }

  window.TokensDraw = {
    doDraw,
    bindDraw(ctx) { /* 初始化，实际绘图在 doDraw 中 */ }
  };
}
