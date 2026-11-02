/* Token 用量 · 悬停提示 + 交互 */
'use strict';
{
  function showTip(i, drawCtx) {
    const { tip, current, currentModels, cssColor, fmtTok, fmtMoney, T } = drawCtx;
    const x = current()[i];
    if (!x) { tip.hidden = true; return; }
    const dim = drawCtx.dim || 'token';
    const dateLine = drawCtx.mode === 'day' ? (x.key + ' ' + x.sub) : '今日 ' + x.sub;
    const models = currentModels()[x.key];
    let html;
    if (dim === 'money') {
      html = '<div class="tip-title">' + dateLine + '</div>';
      html += '<div class="tip-table tip-table-2">';
      html += '<div class="tip-th">消费</div><div class="tip-th">总 Token</div>';
      html += '<div class="tip-td">' + fmtMoney(x.cost) + '</div><div class="tip-td">' + fmtTok(x.total) + '</div>';
      html += '</div>';
      if (models && models.length > 0) {
        html += '<div class="tip-divider"></div><div class="tip-mtable">';
        html += '<div class="tip-mthead"><span>模型</span><span>消费</span></div>';
        models.forEach(m => {
          html += '<div class="tip-mrow">';
          html += '<span class="tip-mname" title="' + T(m.model) + '">' + T(m.model) + '</span>';
          html += '<span>' + fmtMoney(m.cost) + '</span>';
          html += '</div>';
        });
        html += '</div>';
      }
    } else {
      const hr = x.prompt > 0 ? (x.cached / x.prompt * 100).toFixed(1) : '—';
      html = '<div class="tip-title">' + dateLine + '</div>';
      html += '<div class="tip-table">';
      html += '<div class="tip-th tip-name"></div><div class="tip-th">总</div><div class="tip-th">输入</div><div class="tip-th">输出</div><div class="tip-th">命中</div><div class="tip-th">未命中</div><div class="tip-th">命中率</div><div class="tip-th">消费</div>';
      html += '<div class="tip-td tip-name">合计</div>';
      html += '<div class="tip-td">' + fmtTok(x.total) + '</div><div class="tip-td">' + fmtTok(x.prompt) + '</div><div class="tip-td">' + fmtTok(x.completion) + '</div><div class="tip-td" style="color:' + cssColor('--ok') + '">' + fmtTok(x.cached) + '</div><div class="tip-td" style="color:' + cssColor('--red') + '">' + fmtTok(x.uncached) + '</div><div class="tip-td">' + hr + '%</div><div class="tip-td">' + fmtMoney(x.cost) + '</div>';
      if (models && models.length > 0) {
        models.forEach(m => {
          const mTotal = m.p + m.c;
          const mHr = m.p > 0 ? (m.cached / m.p * 100).toFixed(1) : '—';
          html += '<div class="tip-td tip-name" title="' + T(m.model) + '">' + T(m.model) + '</div>';
          html += '<div class="tip-td">' + fmtTok(mTotal) + '</div><div class="tip-td">' + fmtTok(m.p) + '</div><div class="tip-td">' + fmtTok(m.c) + '</div><div class="tip-td" style="color:' + cssColor('--ok') + '">' + fmtTok(m.cached) + '</div><div class="tip-td" style="color:' + cssColor('--red') + '">' + fmtTok(m.uncached) + '</div><div class="tip-td">' + mHr + '%</div><div class="tip-td">' + fmtMoney(m.cost) + '</div>';
        });
      }
      html += '</div>';
    }
    tip.innerHTML = html;
    tip.hidden = false;
    const tipW = tip.offsetWidth || 260;
    const tipH = tip.offsetHeight || 300;
    let left = drawCtx._lastEv.clientX + 16;
    if (left + tipW + 8 > window.innerWidth) left = drawCtx._lastEv.clientX - tipW - 16;
    let top = drawCtx._lastEv.clientY - 12;
    if (top + tipH + 8 > window.innerHeight) top = window.innerHeight - tipH - 8;
    tip.style.left = Math.max(4, left) + 'px';
    tip.style.top = Math.max(4, top) + 'px';
  }

  function bindInteract(wrap, tabs, tip, drawCtx, onLeave) {
    wrap.addEventListener('mousemove', ev => {
      drawCtx._lastEv = ev;
      const data = drawCtx.current();
      const pad = { t: 18, r: 14, b: 30, l: 54 };
      const wrapR = wrap.getBoundingClientRect();
      const slot = (wrapR.width - pad.l - pad.r) / data.length;
      const x = ev.clientX - wrapR.left;
      let idx = Math.floor((x - pad.l) / slot);
      idx = Math.max(0, Math.min(data.length - 1, idx));
      if (idx !== drawCtx.hoverIdx) { drawCtx.hoverIdx = idx; window.TokensDraw.doDraw(drawCtx); }
      else showTip(idx, drawCtx);
    });
    wrap.addEventListener('mouseleave', () => {
      onLeave();
    });
  }

  window.TokensInteract = { bindInteract };
}
