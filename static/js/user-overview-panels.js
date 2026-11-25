/* ============================================================
   个人中心 · 概览 / 模型排行 + 最近调用明细
   ------------------------------------------------------------
   本文件从 user-overview.js 拆出（原文件 414 行 > 200 行硬上限）。
   职责：把 route=overview 返回的 model_rank / recent 两块数据渲染出来，
        接口失败时各自显示空态（不互相牵连）。
   依赖：common.js（App.esc → 由调用方以 T 传入）、chart.js（MiniChart）
   ============================================================ */
'use strict';

window.OverviewPanels = (function () {
  const { fmt } = window.OverviewHero;

  /* ---- 我最常用的模型（第7条） ---- */
  //
  // 用横向条形（MiniChart.hbars）而不是环形：用户要看的是「哪个最费」，
  // 条形按长度排序一眼可读，环形在 6 项时角度差异很难比。
  // 按 Token 排序而非次数：次数多但都是短请求的模型并不消耗额度。
  function renderModelRank(ov, T) {
    const el = document.getElementById('dx-my-models');
    if (!el) return;
    const list = Array.isArray(ov && ov.model_rank) ? ov.model_rank : [];
    if (!list.length) {
      el.innerHTML = '<p class="empty">近 7 天还没有模型调用记录</p>';
      return;
    }
    try {
      MiniChart.hbars({
        el,
        items: list.map(m => ({
          // 模型名来自请求参数（用户可自定义），属不可信内容，必须转义
          label: T(m.model),
          value: +m.tok || 0,
          sub: fmt(m.n) + ' 次',
          color: MiniChart.cssv('--teal', '#62c7d6'),
        })),
        fmt: MiniChart.num,
        emptyText: '近 7 天还没有模型调用记录',
      });
    } catch (e) {
      el.innerHTML = '<p class="empty">模型排行渲染失败</p>';
    }
  }

  /* ---- 最近调用（第7条） ---- */
  //
  // 只读展示，不做任何操作入口：用户想管理密钥去密钥页，想看完整日志去
  // 对应页面。这里的作用是「概览页一眼看到我刚才那次调用成不成、花了多少」。
  function renderRecent(ov, T) {
    const el = document.getElementById('dx-recent');
    if (!el) return;
    const list = Array.isArray(ov && ov.recent) ? ov.recent : [];
    if (!list.length) {
      el.innerHTML = '<p class="empty">还没有调用记录</p>';
      return;
    }
    el.innerHTML = '<div class="dx-rows">' + list.map(r => {
      // 时间只显示「时:分」，同一天内足够辨识；跨天记录在概览页不常见，
      // 真要精确到日期请去日志页。
      const tm = String(r.time || '').replace('T', ' ').slice(11, 16) || '—';
      return '<div class="dx-row">' +
        '<span class="dx-row-n">' + (r.ok ? '✓' : '✕') + '</span>' +
        '<span class="dx-row-l" title="' + T(r.model) + '">' + T(r.model || '未知模型') + '</span>' +
        '<span class="dx-row-v">' + MiniChart.num(r.tokens) + ' tok · ' + fmt(r.ms) + 'ms · ' + T(tm) + '</span>' +
      '</div>';
    }).join('') + '</div>';
  }

  return { renderModelRank, renderRecent };
})();
