/* ============================================================
   管理后台 · 概览 / 页面骨架与 KPI 卡片渲染
   本文件从 admin-dashboard.js 拆出（原文件 271 行 > 200 行硬上限）。
   职责：只产出 HTML 字符串（图标、KPI 卡、hero、整页骨架），
        不发请求、不绑事件、不画图。
   用法：admin-dashboard.js 取数后调 page(ctx)。
   依赖：common.js（App.esc）
   ============================================================ */
'use strict';

window.DashboardRender = (() => {
  const T = App.esc;
  const fmt = n => (+n || 0).toLocaleString();

  // 线性图标：统一 stroke-width 风格，颜色跟随 currentColor（主题切换自动适配）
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

  /**
   * 整页 HTML。
   * @param {object} o
   * @param {object} o.d           dashboard 接口原始数据
   * @param {number} o.todayTotal  今日请求总数（成功+失败）
   * @param {number} o.todayRate   今日成功率（百分比数值）
   * @param {number} o.allTok      全站累积 token
   * @param {number} o.tpTotal     今日 token 合计
   * @param {string} o.alert       载荷降级横幅 HTML（无降级时为空串）
   */
  function page(o) {
    const { d, todayTotal, todayRate, allTok, tpTotal, alert } = o;
    return alert + `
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
          MiniChart.num(tpTotal) + '<span style="font-size:var(--fs-1, 12px);opacity:.62;margin-left:5px">今日</span>',
          `全站累积 <b>${MiniChart.num(allTok)}</b>`)}
        ${kpi('', ICO.src, 'API 源', fmt(d.sources), `启用 <b>${fmt(d.sources_on)}</b> · 停用 <b>${fmt(d.sources - d.sources_on)}</b>`)}
        ${kpi('', ICO.user, '注册用户', fmt(d.users), `客户端密钥 <b>${fmt(d.keys)}</b>`)}
        ${kpi('', ICO.ms, '今日平均耗时', fmt(d.avg_ms) + '<span style="font-size:var(--fs-1, 12px)">ms</span>', '仅统计成功请求')}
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
          <!-- 条形长度是请求次数，脚注给两个 token 数（2026-12-07）：
               「发」= prompt + completion，用户实际发了多少；
               「扣」= 乘跨模型倍率后额度真正掉了多少。
               全部调锚模型时两者相等，调贵模型时「扣」更大。
               见 internal/httpsrv/admindashboard_part2.go 的 dashUsersToday。 -->
          <div class="dx-card-h"><div class="dx-card-t">今日各用户用量</div><span class="dx-card-s">按请求次数排序 · 发=输入+输出 · 扣=额度实扣（含模型倍率）</span></div>
          <div id="dx-users"></div>
        </section>
      </div>`;
  }

  /** 加载失败态：不再一直停在「加载中…」，便于定位是接口还是前端问题 */
  function errorCard(msg) {
    return `<div class="dx-card"><div class="dx-card-t">概览加载失败</div>` +
      `<p class="muted" style="margin:10px 0 14px;word-break:break-all">${T(msg)}</p>` +
      `<button class="btn ghost" id="dx-retry">重试</button></div>`;
  }

  return { page, errorCard, fmt, ICO };
})();
