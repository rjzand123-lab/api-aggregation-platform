/* ============================================================
   管理后台 · 概览（admin/dashboard.html）
   数据：GET /api/admin.php?route=dashboard
   图表：MiniChart（面积/环形/条形），维度用顶部按钮切换
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const fmt = n => (+n || 0).toLocaleString();
  const dayKey = dt => dt.getFullYear() + '-' + String(dt.getMonth() + 1).padStart(2, '0') + '-' + String(dt.getDate()).padStart(2, '0');

  const ICO = {
    ok: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><path d="M4 12.5l5.5 5.5L20 6.5"/></svg>',
    bad: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><path d="M5 5l14 14M19 5L5 19"/></svg>',
    tok: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="10" width="4" height="10" rx="1"/><rect x="10" y="6" width="4" height="14" rx="1"/><rect x="16" y="2" width="4" height="18" rx="1"/></svg>',
    src: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="5" rx="1.5"/><rect x="3" y="12" width="18" height="5" rx="1.5"/></svg>',
    user: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="8" r="3.5"/><path d="M4 21v-1a5 5 0 015-5h6a5 5 0 015 5v1"/></svg>',
    ms: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3.5 2"/></svg>',
  };

  const kpi = (cls, ico, label, value, foot) =>
    `<div class="dx-kpi ${cls}"><div class="dx-kpi-top"><span class="dx-kpi-l">${label}</span><span class="dx-kpi-ico">${ico}</span></div>` +
    `<div class="dx-kpi-v">${value}</div><div class="dx-kpi-f">${foot}</div></div>`;

  async function load() {
    let d;
    try { d = await Api.call('/api/admin.php?route=dashboard'); } catch (e) {
      // 明确失败态：不再一直停在「加载中…」，便于定位是接口还是前端问题
      view.innerHTML = `<div class="dx-card"><div class="dx-card-t">概览加载失败</div>` +
        `<p class="muted" style="margin:10px 0 14px;word-break:break-all">${T(e && e.message ? e.message : e)}</p>` +
        `<button class="btn ghost" id="dx-retry">重试</button></div>`;
      document.getElementById('dx-retry').addEventListener('click', () => { view.innerHTML = '<div class="loading">加载中…</div>'; load(); });
      return;
    }

    // 近 7 天补齐（后端只返回有记录的日期）
    const map = {};
    (d.trend || []).forEach(r => { map[String(r.d)] = r; });
    const days = [];
    for (let i = 6; i >= 0; i--) {
      const dt = new Date();
      dt.setDate(dt.getDate() - i);
      const k = dayKey(dt);
      const r = map[k] || {};
      days.push({
        label: (dt.getMonth() + 1) + '/' + dt.getDate(),
        ok: +r.ok || 0, fail: +r.fail || 0, tok: +r.tok || 0,
        // token 三路分项（2026-11-24）：后端 dashTrend 已返回，之前前端没接，
        // 导致「Token」维度的三条线取值全是 undefined → 画成零线。
        cached: +r.cached || 0,
        uncached: +r.uncached || 0,
        out: +r.out || 0,
      });
    }
    // 无请求的日期按 0 计入：曲线连续、从 0 起波动（用户要的波动感），不做断点
    days.forEach(x => { x.rate = x.ok + x.fail > 0 ? +(x.ok / (x.ok + x.fail) * 100).toFixed(1) : 0; });

    const todayTotal = (+d.today_ok || 0) + (+d.today_fail || 0);
    const todayRate = todayTotal > 0 ? (+d.today_ok / todayTotal * 100) : 0;
    const totalTok = (d.tokens && +d.tokens.total) || 0;
    // 今日 token 分项（2026-11-24）：后端 today_token_parts 提供。
    // 老版本后端没有该字段时按 0 兜底，卡片只是少显示分项，不会报错。
    const tp = d.today_token_parts || {};
    const tpHit = +tp.hit || 0;
    const tpUncached = +tp.uncached || 0;
    const tpOut = +tp.out || 0;
    const tpInput = tp.input != null ? (+tp.input || 0) : tpHit + tpUncached;
    const tpTotal = tp.total != null ? (+tp.total || 0) : tpInput + tpOut;
    // 命中率 = 命中 / 输入（输入为 0 时显示 0，不做除零）
    const tpHr = tpInput > 0 ? +(tpHit / tpInput * 100).toFixed(1) : 0;
    const alert = d.payload_alert
      ? `<div class="alert err" style="margin-bottom:16px;"><b>⚠️ 载荷落盘降级中</b>：请求体/上游响应体写文件失败，正文已回落数据库（将被截断 65535）。原因：${T(d.payload_alert.reason)} · 自 ${T(d.payload_alert.since)} · 已失败 ${+d.payload_alert.count} 次。<br>处理：请在【请求日志】页查看详情；文件恢复可写后自动重新落盘并清除本提示。</div>`
      : '';

    view.innerHTML = alert + `
      <div class="dx-hero">
        <div class="dx-hero-main">
          <div class="dx-hero-t">系统概览<span class="badge ok">运行中</span></div>
          <div class="dx-hero-s">${new Date().toLocaleDateString('zh-CN', { year: 'numeric', month: 'long', day: 'numeric', weekday: 'long' })} · 今日已处理 ${fmt(todayTotal)} 次请求</div>
        </div>
        <div class="dx-hero-side">
          <span class="dx-chip"><i></i>今日成功率 <b>${todayRate.toFixed(1)}%</b></span>
          <span class="dx-chip"><i></i>平均耗时 <b>${fmt(d.avg_ms)}ms</b></span>
          <button class="btn ghost sm" id="dx-refresh">刷新</button>
        </div>
      </div>
      <div class="dx-kpis">
        ${kpi('ok', ICO.ok, '今日成功', fmt(d.today_ok), `累计成功 <b>${fmt(d.total_ok)}</b>`)}
        ${kpi('bad', ICO.bad, '今日失败', fmt(d.today_fail), `占今日 <b>${todayTotal ? (100 - todayRate).toFixed(1) : 0}%</b>`)}
        ${kpi('teal', ICO.tok, '今日总 Token', MiniChart.num(tpTotal),
          `输入 <b>${MiniChart.num(tpInput)}</b> · 输出 <b>${MiniChart.num(tpOut)}</b>`)}
        ${kpi('', ICO.src, 'API 源', fmt(d.sources), `启用 <b>${fmt(d.sources_on)}</b> · 停用 <b>${fmt(d.sources - d.sources_on)}</b>`)}
        ${kpi('', ICO.user, '注册用户', fmt(d.users), `客户端密钥 <b>${fmt(d.keys)}</b>`)}
        ${kpi('', ICO.ms, '今日平均耗时', fmt(d.avg_ms) + '<span style="font-size:13px">ms</span>', '仅统计成功请求')}
        ${kpi(tpHr >= 75 ? 'ok' : tpHr >= 40 ? '' : 'bad', ICO.tok, '今日缓存命中率', tpHr + '%',
          `命中 ${MiniChart.num(tpHit)} / 输入 ${MiniChart.num(tpInput)}`)}
      </div>
      <div class="dx-grid">
        <section class="dx-card">
          <div class="dx-card-h">
            <div class="dx-card-t">近 7 天趋势 <span class="dx-card-s">悬停查看每日明细 · 无请求日按 0 计</span></div>
            <div class="dx-tabs" id="dx-tabs">
              <button type="button" class="dx-tab active" data-dim="req">请求数</button>
              <button type="button" class="dx-tab" data-dim="tok">Token</button>
              <button type="button" class="dx-tab" data-dim="rate">成功率</button>
            </div>
          </div>
          <div class="dx-chart" id="dx-chart"></div>
          <div class="dx-legend" id="dx-legend"></div>
        </section>
        <section class="dx-card">
          <div class="dx-card-h"><div class="dx-card-t">今日成功率</div></div>
          <div class="dx-ring">
            <div class="dx-ring-wrap" id="dx-ring"></div>
            <div class="dx-ring-side">
              <div class="dx-sub"><span>成功</span><b class="ok">${fmt(d.today_ok)}</b></div>
              <div class="dx-sub"><span>失败</span><b class="bad">${fmt(d.today_fail)}</b></div>
              <div class="dx-sub"><span>合计</span><b>${fmt(todayTotal)}</b></div>
            </div>
          </div>
        </section>
      </div>
      <div class="dx-grid even">
        <section class="dx-card">
          <div class="dx-card-h"><div class="dx-card-t">今日各源请求</div><span class="dx-card-s">按成功次数排序</span></div>
          <div id="dx-sources"></div>
        </section>
        <section class="dx-card">
          <div class="dx-card-h"><div class="dx-card-t">今日模型 Top</div><span class="dx-card-s">按调用次数</span></div>
          <div class="dx-rows" id="dx-models"></div>
        </section>
      </div>
      <div class="dx-grid even">
        <section class="dx-card">
          <div class="dx-card-h"><div class="dx-card-t">今日各用户用量</div><span class="dx-card-s">按请求次数排序 · 分别统计成功/失败</span></div>
          <div id="dx-users"></div>
        </section>
      </div>`;

    document.getElementById('dx-refresh').addEventListener('click', () => { load(); });

    /* ---- 趋势图 + 维度切换 ---- */
    const chartEl = document.getElementById('dx-chart');
    const legendEl = document.getElementById('dx-legend');
    const dims = {
      req: {
        series: [{ name: '成功', color: MiniChart.cssv('--ok', '#4fd69a'), values: days.map(x => x.ok) },
                 { name: '失败', color: MiniChart.cssv('--red', '#e0685f'), values: days.map(x => x.fail) }],
        yFmt: MiniChart.num,
      },
      // Token 维度四条线（2026-11-24）：总 Token + 命中 / 未命中 / 输出。
      //
      // 「总 Token」线是主参照（规模），三路拆线看成本结构（命中单价远低于
      // 未命中）。只给拆线时，管理员想看总量得自己把三个数相加。
      // 口径：总 = 命中 + 未命中 + 输出，与后端 tok 字段一致。
      tok: {
        series: [
          { name: '总 Token', color: MiniChart.cssv('--ink', '#e8edf5'), values: days.map(x => x.tok) },
          { name: '输入·命中', color: MiniChart.cssv('--ok', '#4fd69a'), values: days.map(x => x.cached) },
          { name: '输入·未命中', color: MiniChart.cssv('--amber', '#f0b45b'), values: days.map(x => x.uncached) },
          { name: '输出', color: MiniChart.cssv('--teal', '#62c7d6'), values: days.map(x => x.out) },
        ],
        yFmt: MiniChart.num,
      },
      rate: {
        series: [{ name: '成功率', color: MiniChart.cssv('--amber', '#f0b45b'), values: days.map(x => x.rate) }],
        yFmt: v => (+v).toFixed(0) + '%',
        max: 100, // 纵轴固定从 0 到 100%，波动从零基线开始
      },
    };
    let dim = 'req';
    function draw(emptyText) {
      try {
      const cfg = dims[dim];
      MiniChart.area({ el: chartEl, labels: days.map(x => x.label), series: cfg.series, yFmt: cfg.yFmt, height: 224, emptyText, min: cfg.min, max: cfg.max });
      legendEl.innerHTML = cfg.series.map(s => `<span class="dx-lg"><i style="background:${s.color}"></i>${s.name}</span>`).join('');
      } catch (err) { chartEl.innerHTML = '<p class="mc-empty">图表渲染失败：' + err.message + '</p>'; }
    }
    draw('近 7 天暂无请求记录');
    document.getElementById('dx-tabs').addEventListener('click', ev => {
      const btn = ev.target.closest('.dx-tab');
      if (!btn || btn.dataset.dim === dim) return;
      dim = btn.dataset.dim;
      ev.currentTarget.querySelectorAll('.dx-tab').forEach(b => b.classList.toggle('active', b === btn));
      draw('该维度近 7 天暂无数据');
    });

    /* ---- 成功率环形 ---- */
    MiniChart.donut({
      el: document.getElementById('dx-ring'),
      pct: +todayRate.toFixed(1),
      sub: '今日成功占比',
      color: todayRate >= 95 ? MiniChart.cssv('--ok', '#4fd69a') : todayRate >= 80 ? MiniChart.cssv('--amber', '#f0b45b') : MiniChart.cssv('--red', '#e0685f'),
    });

    /* ---- 各源请求条形 ---- */
    MiniChart.hbars({
      el: document.getElementById('dx-sources'),
      // label 由 hbars 直接拼进 innerHTML，必须在这里先转义：
      // 源名来自数据库，属不可信内容，原样拼入等于存储型 XSS。
      items: (d.sources_today || []).map(s => ({
        label: T(s.name),
        value: (+s.ok_n || 0) + (+s.fail_n || 0),
        sub: `成 ${+s.ok_n} · 败 ${+s.fail_n}`,
        color: +s.fail_n > 0 ? MiniChart.cssv('--amber', '#f0b45b') : MiniChart.cssv('--ok', '#4fd69a'),
      })),
      fmt: MiniChart.num,
      emptyText: '今天还没有请求记录',
    });

    /* ---- 各用户用量条形（分散显示每个用户今天用了多少） ---- */
    MiniChart.hbars({
      el: document.getElementById('dx-users'),
      items: (d.users_today || []).map(u => ({
        // 用户名同样来自数据库，先转义再拼 HTML
        label: T(u.username),
        value: (+u.ok_n || 0) + (+u.fail_n || 0),
        sub: `成 ${+u.ok_n} · 败 ${+u.fail_n} · ${MiniChart.num(u.tok)} tok`,
        color: +u.fail_n > 0 ? MiniChart.cssv('--amber', '#f0b45b') : MiniChart.cssv('--ok', '#4fd69a'),
      })),
      fmt: MiniChart.num,
      emptyText: '今天还没有用户请求',
    });

    /* ---- 模型 Top ---- */
    const models = (d.top_models || []);
    document.getElementById('dx-models').innerHTML = models.length
      ? models.map((m, i) => `<div class="dx-row"><span class="dx-row-n">${i + 1}</span>` +
          `<span class="dx-row-l" title="${T(m.model)}">${T(m.model)}</span>` +
          `<span class="dx-row-v">${fmt(m.n)}</span></div>`).join('')
      : '<p class="empty">今天还没有模型调用</p>';

    // 主题切换后重绘图表（CSS 变量取色）
    if (!window.__dxThemeWatch) {
      window.__dxThemeWatch = true;
      new MutationObserver(() => {
        if (document.getElementById('dx-chart')) { draw(dim === 'req' ? '近 7 天暂无请求记录' : '该维度近 7 天暂无数据'); }
      }).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    }
  }

  load();
})();
