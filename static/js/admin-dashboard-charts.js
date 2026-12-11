/* ============================================================
   管理后台 · 概览 / 图表区（趋势 / 环形 / 条形 / 模型 Top）
   本文件从 admin-dashboard.js 拆出（原文件 271 行 > 200 行硬上限）。
   职责：把已取到的数据画成 MiniChart 图形，并处理维度切换与悬停明细。
        页面骨架在 admin-dashboard-render.js，取数与数据整理在 admin-dashboard.js。
   依赖：chart.js（MiniChart）、common.js（App.esc）
   ============================================================ */
'use strict';

window.DashboardCharts = (() => {
  const T = App.esc;

  /**
   * 画全部图表并绑维度切换。
   * @param {object} ctx
   * @param {object} ctx.d          dashboard 接口原始数据
   * @param {Array}  ctx.days       近 7 天数据（已补齐，含 label/ok/fail/tok/rate）
   * @param {number} ctx.todayRate  今日成功率（百分比数值）
   * @param {Function} ctx.fmt      数字千分位格式化
   * @returns {{draw:Function}}  draw(emptyText) 供主题切换时重绘
   */
  function mount(ctx) {
    const { d, days, todayRate, fmt } = ctx;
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
          (cfg.note ? `<span class="dx-lg" style="opacity:.72;font-size:var(--fs-1, 11px)">${cfg.note}</span>` : '');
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
        sub: (() => {
          // 命中率按源拆分（2026-12-11）：合计命中率会被「不上报缓存」
          // 的源拉低，只有逐源显示才能一眼看出是哪条渠道的问题。
          // reports_cache=false 时显示「缓存未提供」，不能显示 0%——
          // 0% 的含义是「上报了但一次没命中」，两者不是一回事。
          let hit = '';
          if (+s.prompt > 0) {
            if (s.cache_state === 'unreported') {
              hit = ' · 缓存明细未提供';
            } else if (s.cache_state === 'unknown') {
              hit = ' · 缓存情况未知';
            } else {
              hit = ` · 命中 ${(+s.hit_rate || 0).toFixed(1)}%`;
            }
          }
          return `成 ${+s.ok_n} · 败 ${+s.fail_n}${hit}`;
        })(),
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
        // 两个数都要（2026-12-07）：
        //   tok    = 用户实际发了多少 token（prompt + completion）
        //   billed = 按跨模型倍率折算后额度真正掉了多少
        // 全部调锚模型时两者相等；调贵模型时 billed > tok，差额就是倍率。
        // 只给 tok 会让人以为"额度掉得快是漏扣"，只给 billed 则看不出真实请求量。
        sub: `成 ${+u.ok_n} · 败 ${+u.fail_n} · 发 ${MiniChart.num(u.tok)} · 扣 ${MiniChart.num(u.billed)} tok`,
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

    return { draw };
  }

  return { mount };
})();
