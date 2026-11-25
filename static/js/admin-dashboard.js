/* ============================================================
   管理后台 · 概览（admin/dashboard.html）
   数据：GET /api/admin.php?route=dashboard
   图表：MiniChart（面积/环形/条形），维度用顶部按钮切换

   2026-11-25 拆分（原文件 271 行 > 200 行硬上限）：
     · 页面骨架 + KPI 卡 → admin-dashboard-render.js
     · 图表区（趋势/环形/条形/模型 Top）→ admin-dashboard-charts.js
     · 本文件 → 取数、近 7 天补齐、装配与主题重绘
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const fmt = DashboardRender.fmt;
  const dayKey = dt => dt.getFullYear() + '-' + String(dt.getMonth() + 1).padStart(2, '0') + '-' + String(dt.getDate()).padStart(2, '0');

  async function load() {
    let d;
    try { d = await Api.call('/api/admin.php?route=dashboard'); } catch (e) {
      // 明确失败态：不再一直停在「加载中…」，便于定位是接口还是前端问题
      view.innerHTML = DashboardRender.errorCard(e && e.message ? e.message : e);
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

    view.innerHTML = DashboardRender.page({ d, todayTotal, todayRate, allTok, tpTotal, alert });

    document.getElementById('dx-refresh').addEventListener('click', () => { load(); });

    /* ---- 图表区（趋势/环形/条形/模型 Top） ---- */
    const charts = DashboardCharts.mount({ d, days, todayRate, fmt });

    // 主题切换后重绘图表（CSS 变量取色）
    if (!window.__dxThemeWatch) {
      window.__dxThemeWatch = true;
      new MutationObserver(() => {
        if (document.getElementById('dx-chart')) { charts.draw('该维度近 7 天暂无数据'); }
      }).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    }
  }

  load();
})();
