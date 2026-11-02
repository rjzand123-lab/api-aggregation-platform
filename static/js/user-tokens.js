/* ============================================================
   个人中心 · Token 用量（user/tokens.html）— 主文件
   数据加载、序列补齐、模型索引构建
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) { return; }
  UserCommon.bindLogout();
  document.getElementById('top-user').textContent = me.username;

  const view = document.getElementById('app-view');
  const T = App.esc;

  function cssColor(name, fb) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || fb;
  }
  function fmtTok(n) {
    if (n >= 1e8) return (n / 1e8).toFixed(1) + '亿';
    if (n >= 1e4) return (n / 1e4).toFixed(n >= 1e6 ? 0 : 1) + '万';
    return String(Math.round(n));
  }
  function fill(rows, mode) {
    const map = {};
    rows.forEach(x => { map[x.d ?? x.h] = x; });
    const WEEK = ['日', '一', '二', '三', '四', '五', '六'];
    const out = [];
    if (mode === 'day') {
      const today = new Date();
      for (let i = 13; i >= 0; i--) {
        const d = new Date(today.getFullYear(), today.getMonth(), today.getDate() - i);
        const key = d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0') + '-' + String(d.getDate()).padStart(2, '0');
        out.push(build(d, key, String(d.getMonth() + 1) + '/' + d.getDate(), '周' + WEEK[d.getDay()], map[key]));
      }
    } else {
      for (let h = 0; h < 24; h++) {
        const x = map[h] || {};
        const label = h + ':00';
        const title = String(h).padStart(2, '0') + ':00 ~ ' + String(h + 1).padStart(2, '0') + ':00';
        out.push(build(null, label, label, title, x));
      }
    }
    return out;
  }
  function build(date, key, label, sub, x) {
    x = x || {};
    const prompt = +x.p || 0;
    const cached = +x.cached || 0;
    return { date, key, label, sub, total: prompt + (+x.c || 0), cached,
      uncached: Math.max(0, prompt - cached), prompt, completion: +x.c || 0, cost: +x.cost || 0 };
  }
  function buildModelIndex(rows, mode) {
    const idx = {};
    rows.forEach(x => {
      const key = mode === 'day' ? x.d : (+x.h + ':00');
      if (!idx[key]) idx[key] = [];
      idx[key].push({ model: x.model, p: +x.p || 0, c: +x.c || 0, cached: +x.cached || 0, cost: +x.cost || 0, uncached: Math.max(0, (+x.p || 0) - (+x.cached || 0)) });
    });
    return idx;
  }

  async function loadTokens() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/user.php?route=tokens', {}, true); } catch (e) { return; }
    const dayData = fill(d.days || [], 'day');
    const hourData = fill(d.hours || [], 'hour');
    const dayModels = buildModelIndex(d.day_models || [], 'day');
    const hourModels = buildModelIndex(d.hour_models || [], 'hour');
    let mode = 'day';
    let dim = 'token';
    const fmtMoney = n => '¥' + (+(n || 0)).toFixed(4);
    const hints = {
      token: '柱高＝输入（命中+未命中）＋输出，悬停查看缓存命中明细',
      money: '柱高＝消费金额（含缓存命中优惠价），悬停查看模型消费明细',
    };

    view.innerHTML = `
      <div class="card">
        <div class="tok-head">
          <div class="tok-tabs" id="tok-tabs">
            <button type="button" class="tok-tab active" data-mode="day">每日</button>
            <button type="button" class="tok-tab" data-mode="hour">今日逐小时</button>
          </div>
          <div class="tok-legend">
            <span class="tok-tabs" id="tok-dims">
              <button type="button" class="tok-tab active" data-dim="token">Token</button>
              <button type="button" class="tok-tab" data-dim="money">金额</button>
            </span>
            <span class="tok-lg tok-legend-token"><i class="dot" style="background:var(--red)"></i>未命中</span>
            <span class="tok-lg tok-legend-token"><i class="dot" style="background:var(--ok)"></i>缓存命中</span>
            <span class="tok-lg tok-legend-token"><i class="dot" style="background:var(--amber)"></i>输出</span>
            <span class="tok-lg tok-legend-money" hidden><i class="dot" style="background:var(--teal)"></i>消费金额</span>
          </div>
        </div>
        <div class="tok-chart-wrap" id="tok-chart-wrap">
          <canvas id="tok-chart"></canvas>
          <div class="tok-tip" id="tok-tip" hidden></div>
        </div>
        <p class="hint" style="margin-top:6px" id="tok-hint">${hints.token}</p>
      </div>`;

    const canvas = document.getElementById('tok-chart');
    const wrap = document.getElementById('tok-chart-wrap');
    const tip = document.getElementById('tok-tip');
    const tabs = document.getElementById('tok-tabs');
    const dims = document.getElementById('tok-dims');
    const hint = document.getElementById('tok-hint');
    let hoverIdx = null;

    function current() { return mode === 'day' ? dayData : hourData; }
    function currentModels() { return mode === 'day' ? dayModels : hourModels; }

    // 绑定绘图和交互
    const drawCtx = { canvas, wrap, tip, fmtMoney, get mode() { return mode; }, get dim() { return dim; },
      get hoverIdx() { return hoverIdx; }, set hoverIdx(v) { hoverIdx = v; },
      current, currentModels, cssColor, fmtTok, T };
    window.TokensDraw.bindDraw(drawCtx);
    window.TokensInteract.bindInteract(wrap, tabs, tip, drawCtx, () => { hoverIdx = null; tip.hidden = true; window.TokensDraw.doDraw(drawCtx); });

    tabs.addEventListener('click', ev => {
      const btn = ev.target.closest('.tok-tab');
      if (!btn) return;
      mode = btn.dataset.mode;
      tabs.querySelectorAll('.tok-tab').forEach(b => b.classList.toggle('active', b === btn));
      hoverIdx = null; tip.hidden = true;
      window.TokensDraw.doDraw(drawCtx);
    });

    dims.addEventListener('click', ev => {
      const btn = ev.target.closest('.tok-tab');
      if (!btn || btn.dataset.dim === dim) return;
      dim = btn.dataset.dim;
      dims.querySelectorAll('.tok-tab').forEach(b => b.classList.toggle('active', b === btn));
      document.querySelectorAll('.tok-legend-token').forEach(el => { el.hidden = dim !== 'token'; });
      document.querySelectorAll('.tok-legend-money').forEach(el => { el.hidden = dim !== 'money'; });
      hint.textContent = hints[dim];
      hoverIdx = null; tip.hidden = true;
      window.TokensDraw.doDraw(drawCtx);
    });

    window.TokensDraw.doDraw(drawCtx);
    const ro = new ResizeObserver(() => window.TokensDraw.doDraw(drawCtx));
    ro.observe(wrap);
    new MutationObserver(() => window.TokensDraw.doDraw(drawCtx)).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
  }

  loadTokens();
})();
