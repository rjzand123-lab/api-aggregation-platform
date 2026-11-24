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
      });
    }
    // 无请求的日期按 0 计入：曲线连续、从 0 起波动（用户要的波动感），不做断点
    days.forEach(x => { x.rate = x.ok + x.fail > 0 ? +(x.ok / (x.ok + x.fail) * 100).toFixed(1) : 0; });

    const todayTotal = (+d.today_ok || 0) + (+d.today_fail || 0);
    const todayRate = todayTotal > 0 ? (+d.today_ok / todayTotal * 100) : 0;
    // 全站累积 token（第3条）：后端 tokens_all 优先读 usage_totals 独立累计表，
    // 缺失时回退 SUM(usage_daily)。老版本后端无此字段时按 0 兜底。
    const allTok = +d.tokens_all || 0;
    // 今日 token 分项（2026-11-24）：后端 today_token_parts 提供。
    // 老版本后端没有该字段时按 0 兜底，卡片只是少显示分项，不会报错。
    const tp = d.today_token_parts || {};
    const tpOut = +tp.out || 0;
    const tpTotal = tp.total != null ? (+tp.total || 0) : (+tp.input || 0) + tpOut;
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
        ${/* 第3条：总 Token 卡片区分「今日」与「全站累积」——上面今日、下面累积。 */
          /* 主数字给今日（管理员最常看当天），脚注给全站累积并显式标注， */
          /* 两者都带单位标签，避免被看混成一个数。 */ ''}
        ${kpi('teal', ICO.tok, '总 Token',
          MiniChart.num(tpTotal) + '<span style="font-size:12px;opacity:.62;margin-left:5px">今日</span>',
          `全站累积 <b>${MiniChart.num(allTok)}</b>`)}
        ${kpi('', ICO.src, 'API 源', fmt(d.sources), `启用 <b>${fmt(d.sources_on)}</b> · 停用 <b>${fmt(d.sources - d.sources_on)}</b>`)}
        ${kpi('', ICO.user, '注册用户', fmt(d.users), `客户端密钥 <b>${fmt(d.keys)}</b>`)}
        ${kpi('', ICO.ms, '今日平均耗时', fmt(d.avg_ms) + '<span style="font-size:13px">ms</span>', '仅统计成功请求')}
      </div>
      <div class="dx-grid">
        <section class="dx-card">
          <div class="dx-card-h">
            <div class="dx-card-t">近 7 天趋势 <span class="dx-card-s">悬停查看每日明细 · 无请求日按 0 计</span></div>
            <div class="dx-tabs" id="dx-tabs">
              <button type="button" class="dx-tab active" data-dim="tok">Token</button>
              <button type="button" class="dx-tab" data-dim="req">请求数</button>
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

    // 悬停明细：按天索引「用户 × 模型 → token」（2026-11-24 第5条）。
    //
    // 后端 trend_user_model 是 { "2026-11-24": [{user, model, tok, n, hit}, ...] }。
    // 这里按 label（M/D）反查对应日期，因为图表横轴用的是 label 而不是原始日期。
    const umByDay = {};
    Object.keys(d.trend_user_model || {}).forEach(k => {
      // k 是 "YYYY-MM-DD"，转成与 days 相同的 label 格式（M/D）后建索引
      const p = String(k).split('-');
      if (p.length === 3) umByDay[(+p[1]) + '/' + (+p[2])] = d.trend_user_model[k] || [];
    });

    // Token 维度悬停补充区：逐条列出「某用户 · 某模型 → 多少 token」。
    // 只在该维度显示——请求数/成功率维度下这份明细与曲线对不上，容易误导。
    function umTipHtml(label) {
      const list = umByDay[label] || [];
      if (!list.length) return '<div class="mc-tip-sep"><div class="mc-tip-hd">当天无模型级明细</div></div>';
      const rows = list.map(x =>
        '<div class="mc-tip-x">' +
          '<span title="' + T(x.user) + ' / ' + T(x.model) + '">' + T(x.user) + ' · ' + T(x.model) + '</span>' +
          '<b>' + MiniChart.num(x.tok) + '</b>' +
          '<em>' + fmt(x.n) + '次</em>' +
        '</div>').join('');
      return '<div class="mc-tip-sep"><div class="mc-tip-hd">用户 · 模型 → 总 Token</div>' + rows + '</div>';
    }

    const dims = {
      // Token 维度放第一位（2026-11-24 第5条：token 第一、请求数第二）。
      //
      // 只画一条总 Token 线：管理员看趋势要的是「总量怎么变」，
      // 三条拆线互相压盖反而看不清；成本结构（命中/未命中/输出）
      // 已在悬停明细里按「用户×模型」逐条列出，信息更细且不占图面。
      tok: {
        series: [{ name: '总 Token', color: MiniChart.cssv('--teal', '#62c7d6'), values: days.map(x => x.tok) }],
        yFmt: MiniChart.num,
        // 图内说明：单线图必须自己讲清这条线代表什么
        note: '每天的总 Token；悬停可看各用户各模型分别产生多少',
        extraTip: (idx) => umTipHtml(days[idx] && days[idx].label),
      },
      req: {
        series: [{ name: '成功', color: MiniChart.cssv('--ok', '#4fd69a'), values: days.map(x => x.ok) },
                 { name: '失败', color: MiniChart.cssv('--red', '#e0685f'), values: days.map(x => x.fail) }],
        yFmt: MiniChart.num,
      },
      rate: {
        series: [{ name: '成功率', color: MiniChart.cssv('--amber', '#f0b45b'), values: days.map(x => x.rate) }],
        yFmt: v => (+v).toFixed(0) + '%',
        max: 100, // 纵轴固定从 0 到 100%，波动从零基线开始
      },
    };
    let dim = 'tok';
    function draw(emptyText) {
      try {
        const cfg = dims[dim];
        MiniChart.area({
          el: chartEl, labels: days.map(x => x.label), series: cfg.series,
          yFmt: cfg.yFmt, height: 224, emptyText, min: cfg.min, max: cfg.max,
          extraTip: cfg.extraTip,
        });
        legendEl.innerHTML = cfg.series.map(s => `<span class="dx-lg"><i style="background:${s.color}"></i>${s.name}</span>`).join('') +
          (cfg.note ? `<span class="dx-lg" style="opacity:.72;font-size:12px">${cfg.note}</span>` : '');
      } catch (err) { chartEl.innerHTML = '<p class="mc-empty">图表渲染失败：' + err.message + '</p>'; }
    }
    draw('近 7 天暂无用量记录');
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
        if (document.getElementById('dx-chart')) { draw('该维度近 7 天暂无数据'); }
      }).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    }
  }

  load();
})();
