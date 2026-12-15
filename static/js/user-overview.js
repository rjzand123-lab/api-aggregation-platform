/* ============================================================
   个人中心 · 概览（user/index.html）入口
   ------------------------------------------------------------
   本文件从原 user-overview.js 拆出（原文件 414 行 > 200 行硬上限）。
   拆分结果（HTML 中的加载顺序即下列顺序）：
     user-overview-hero.js    页面骨架 HTML + KPI 小工具（fmt/money）
     user-overview-cards.js   余额预警条 + 额外额度卡片（依赖 hero 的 money）
     user-overview-panels.js  模型用量排行 + 最近调用明细
     user-overview-chart.js   近 7 天趋势图（维度切换 + 主题重绘）
     user-overview.js         本文件：取数、组装、绑定
   数据：/api/user?route=me（今日汇总）+ route=overview（近 7 天趋势）
   图表：MiniChart，维度用按钮切换（Token / 消费 / 请求数）
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) {
    // 明确失败态：避免一直停在「加载中…」
    const box = document.getElementById('app-view');
    box.innerHTML = '<div class="dx-card"><div class="dx-card-t">概览加载失败</div>' +
      '<p class="muted" style="margin:10px 0 14px;word-break:break-all">' + App.esc(e && e.message ? e.message : e) + '</p>' +
      '<button class="btn ghost" id="dx-retry">重试</button></div>';
    document.getElementById('dx-retry').addEventListener('click', () => location.reload());
    return;
  }
  UserCommon.bindLogout();

  // 自用模式：渲染前取一次站点形态，隐藏余额/等级等运营概念；真正拦截在服务端。
  let selfUse = false;
  try {
    const mr = await fetch('/api/public?route=mode', { credentials: 'same-origin' });
    const md = await mr.json();
    selfUse = !!(md && md.data && md.data.self_use);
  } catch (e) { selfUse = false; }

  document.getElementById('top-user').textContent = me.nickname || me.username;
  const view = document.getElementById('app-view');
  const T = App.esc;
  const apiBase = location.protocol + '//' + location.host + '/v1';
  const apiRoot = location.protocol + '//' + location.host;

  // API 暂停状态只认后端下发的 me.api_banned，前端不按等级推导。
  const locked = !!me.api_banned;
  const lockReason = me.api_ban_reason || '';
  const hr = +me.today_hit_rate || 0;
  const hrColorOf = v => v >= 75 ? MiniChart.cssv('--ok', '#4fd69a') : v >= 40 ? MiniChart.cssv('--amber', '#f0b45b') : MiniChart.cssv('--red', '#e0685f');
  const hrColor = hrColorOf(hr);

  // 今日 token 三路拆解：命中 + 未命中 = 输入，输出独立；与 me.today_tokens 同口径。
  const hitTok = +me.today_cached || 0;
  const uncachedTok = +me.today_uncached || 0;
  const inTok = hitTok + uncachedTok;

  // 其中有多少输入来自「不返回缓存明细」的接入方式（2026-12-11）。
  // 这部分在上面的拆分里被算进了「未命中」，但它未必真的没命中，
  // 所以卡片要单独说明，不能让用户拿 0% 当成真实缓存表现。
  const unreportedTok = Math.min(inTok, Math.max(0, +me.cache_unreported_input || 0));
  // 其中落在「未命中」里的量；老后端没有该字段时按全部无法判断处理。
  const unreportedMiss = Math.min(
    uncachedTok,
    me.cache_unreported_miss != null ? Math.max(0, +me.cache_unreported_miss || 0) : unreportedTok
  );
  const reportedPrompt = +me.reported_prompt || Math.max(0, inTok - unreportedTok);
  // 可统计范围内的命中率；老后端没有该字段时在前端按同一口径兜底。
  const reportedHr = me.reported_hit_rate != null
    ? (+me.reported_hit_rate || 0)
    : (reportedPrompt > 0 ? Math.round(hitTok / reportedPrompt * 1000) / 10 : 0);
  // 环形图只在存在可统计输入时画「可统计命中率」；
  // 全部输入都不上报缓存时显示「—」，避免用 0% 冒充真实命中率。
  const hasUnreported = unreportedTok > 0;
  const canReportHit = hasUnreported && reportedPrompt > 0;
  const ringHr = canReportHit ? reportedHr : hr;
  // 输出 token：优先用后端显式字段，缺失时用「总量 - 输入」兜底
  // （老版本后端只回 today_tokens，不兜底会把输出显示成 0）
  const outTok = me.today_completion != null
    ? (+me.today_completion || 0)
    : Math.max(0, (+me.today_tokens || 0) - inTok);
  const hour = new Date().getHours();
  const greet = hour < 6 ? '夜深了' : hour < 12 ? '上午好' : hour < 18 ? '下午好' : '晚上好';

  // 页面骨架（KPI 卡 / 图表容器 / 指引 / 告警与额度卡片）由各分片生成
  const ctx = { me, selfUse, T, hr, hitTok, uncachedTok, outTok, unreportedTok, unreportedMiss, reportedPrompt, reportedHr, ringHr, locked, lockReason, greet, apiBase, apiRoot };
  view.innerHTML = OverviewHero.html(ctx);

  const copy = (id, text, msg) => document.getElementById(id).addEventListener('click', () => {
    App.copyText(text); if (msg) App.flash(msg);
  });
  copy('qb-copy', apiBase);
  copy('qb-root-copy', apiRoot, '已复制 Anthropic Base URL');
  copy('qb-chat-copy', apiBase + '/chat/completions', '已复制 OpenAI 完整地址');
  copy('qb-msg-copy', apiBase + '/messages', '已复制 Anthropic 完整地址');
  copy('qb-bal-copy', apiBase + '/user/balance', '已复制余额接口');
  // 额度包接口（2026-11-25 新增）：元素可能因自用模式被后端裁剪掉，
  // 直接取元素会抛错，因此先判存在再绑定。
  if (document.getElementById('qb-quota-copy')) {
    copy('qb-quota-copy', apiBase + '/user/quota', '已复制额度包接口');
  }

  /* ---- 命中率环形 ---- */
  MiniChart.donut({
    el: document.getElementById('dx-ring'),
    pct: canReportHit ? ringHr : 0,
    big: hasUnreported && !canReportHit ? '—' : (canReportHit ? reportedHr + '%' : hr + '%'),
    sub: canReportHit ? '可统计渠道 · 按输入 Token' : (hasUnreported ? '上游未提供缓存明细' : '按今日输入 Token'),
    color: canReportHit ? hrColorOf(reportedHr) : (hasUnreported ? MiniChart.cssv('--ink-faint', '#6b7a90') : hrColor),
  });

  /* ---- 近 7 天趋势（接口失败时只降级图表，不影响其余内容） ---- */
  let ovData = null;
  try {
    ovData = await Api.call('/api/user?route=overview');
  } catch (e) {
    ovData = null;
  }

  /* ---- 第7条两块新内容：先渲染，再画趋势图 ---- */
  /* 顺序有讲究：趋势图失败时下面有 return，若把这两块放在后面， */
  /* 一次图表接口异常会把「最近调用」也一起吞掉——它们的数据来源不同， */
  /* 不应该互相牵连。 */
  OverviewPanels.renderModelRank(ovData, T);
  OverviewPanels.renderRecent(ovData, T);

  OverviewChart.mount(ovData);
})();
