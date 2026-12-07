/* ============================================================
   个人中心 · 概览 / 告警与额度卡片（余额预警条 + 额外额度）
   ------------------------------------------------------------
   本文件从 user-overview.js 拆出（原文件 414 行 > 200 行硬上限）。
   职责：两个「有数据才渲染」的提示块，都返回 HTML 字符串给页面骨架拼装。
        页面骨架在 user-overview-hero.js，入口在 user-overview.js。
   加载顺序：本文件须在 user-overview-hero.js 之后（下方解构其 money）。
   依赖：common.js（App.esc → 由调用方以 T 传入）、chart.js（MiniChart.num）
   ============================================================ */
'use strict';

window.OverviewCards = (function () {
  const { money } = window.OverviewHero;

  /**
   * 余额预警条（2026-11-24 第7条）。
   *
   * 只在「算得出预计可用天数」且天数偏少时显示：
   *   - days_left < 0  → 近 7 天没消费过，无法预估，不显示（新用户不该被催充值）
   *   - days_left >= 14 → 余额充足，不打扰
   *   - 0 < days_left < 14 → 提示还能用几天
   *   - days_left <= 0  → 余额已不足以支撑当前日均消费，红色告警
   *
   * 自用模式不显示：自用场景没有「余额不足」这回事（后端余额恒为 0，
   * 显示出来只会莫名其妙）。
   *
   * @param {object} m    /me 返回的数据
   * @param {object} c    上下文 {selfUse}
   */
  function balanceWarn(m, c) {
    if (c.selfUse) return '';
    const left = +m.days_left;
    if (!isFinite(left) || left < 0) return '';
    if (left >= 14) return '';
    const urgent = left <= 3;
    const txt = left <= 0
      ? '余额已不足以支撑你近 7 天的日均消费（日均 <b>' + money(m.avg_spent_7d) + '</b>），请及时充值以免调用中断。'
      : '按近 7 天日均消费 <b>' + money(m.avg_spent_7d) + '</b> 计算，余额预计还能用 <b>' +
        (left >= 1 ? left.toFixed(0) + ' 天' : '不到 1 天') + '</b>。';
    return `<div class="notice ${urgent ? 'err' : ''}" style="margin-top:14px;">
      ${urgent ? '⚠️' : '💡'} ${txt}
      <a href="/user/wallet.html" style="margin-left:6px;">去充值 →</a></div>`;
  }

  /**
   * 额外额度卡片（2026-11-24）。
   *
   * 只在「确实有额度」时渲染：没有额度却显示一个空卡片，等于告诉用户
   * 「这里本来有个东西」（自用模式同理——后端返回 exists=false 时不渲染）。
   *
   * 状态文案与百分比全部来自后端，前端不自己判过期/用尽，避免与后端口径漂移。
   *
   * @param {object} ex   me.extra
   * @param {object} c    上下文 {me, T}
   */
  function extraCard(ex, c) {
    if (!ex || !ex.exists) return '';
    const { me, T } = c;
    const pct = Math.max(0, Math.min(100, +ex.percent || 0));
    const st = ex.status;
    const cls = st === 'active' ? 'on' : 'off';
    const color = pct >= 90 ? '#e0685f' : pct >= 70 ? '#f0b45b' : '#4fd69a';
    const remain = +ex.token_remain < 0
      ? '<b>不限量</b>'
      : '<b>' + MiniChart.num(ex.token_remain) + '</b> tokens';
    // 多份额度（2026-11-25）：合计剩余是各份之和，这里显式说明「共几份」
    // 与「哪份先到期」，否则用户看到额度突然变少会以为被扣了。
    const batchLine = (+ex.batch_count > 1)
      ? `<p style="margin:0 0 8px;font-size:var(--fs-1, 11px);opacity:.85;">
          你共有 <b>${+ex.batch_count}</b> 份额额度，各自到期、互不影响
          ${ex.earliest_expire ? '；其中一份将在 <b>' + T(ex.earliest_expire) + '</b> 到期' : ''}</p>`
      : '';

    // 逐份明细（2026-11-25）：只给合计数字的话，用户不知道「哪份先失效、
    // 各剩多少」，额度突然变少时会以为被乱扣。逐份列出即可自证。
    // 单份时不重复展示（上面那行已经说清楚了），避免同一信息出现两遍。
    const list = Array.isArray(ex.batches) ? ex.batches : [];
    const batchesHtml = (list.length > 1) ? `
      <div style="margin:10px 0 8px;">
        ${list.map(b => {
          const bp = Math.max(0, Math.min(100, +b.percent || 0));
          const bc = bp >= 90 ? '#e0685f' : bp >= 70 ? '#f0b45b' : '#4fd69a';
          const br = +b.token_remain < 0
            ? '<b>不限量</b>'
            : '<b>' + MiniChart.num(b.token_remain) + '</b>';
          return `<div style="border:1px solid rgba(255,255,255,.10);border-radius:8px;
              padding:8px 10px;margin-bottom:6px;">
            <div style="font-size:var(--fs-1, 11px);">
              <b>${T(b.tier_names)}</b>档 · 剩 ${br} tokens
              ${b.expire_at ? ' · <span style="opacity:.8;">' + T(b.expire_at) + ' 到期</span>'
                            : ' · <span style="opacity:.8;">永不过期</span>'}
            </div>
            ${+b.unlimited ? '' : `
            <div style="margin:5px 0 2px;height:5px;border-radius:3px;
                background:rgba(255,255,255,.08);overflow:hidden;">
              <div style="height:100%;width:${bp}%;border-radius:3px;background:${bc};"></div>
            </div>
            <div style="font-size:var(--fs-1, 11px);opacity:.7;">
              已用 ${MiniChart.num(b.token_used)} / ${MiniChart.num(b.token_limit)}（${bp}%）
            </div>`}
          </div>`;
        }).join('')}
      </div>` : '';

    return `
      <details class="dx-card dx-guide" style="margin-top:14px;">
        <summary>额外额度 · ${T(ex.tier_names)}档
          <span class="badge ${cls}" style="margin-left:8px;">${T(ex.status_name)}</span>
          <span class="dx-caret">▸</span></summary>
        <div class="dx-guide-body">
          <p>管理员为你开放了 <b>${T(ex.tier_names)}</b> 档模型的调用权限，可用额度：${remain}
            ${ex.expire_at ? '　到期时间：<b>' + T(ex.expire_at) + '</b>' : '　<b>永不过期</b>'}
            ${ex.deduct_name ? '　计费方式：<b>' + T(ex.deduct_name) + '</b>' : ''}</p>
          ${batchLine}
          ${batchesHtml}
          ${ex.unlimited ? '' : `
          <div style="margin:8px 0 4px;height:8px;border-radius:4px;background:rgba(255,255,255,.08);overflow:hidden;">
            <div style="height:100%;width:${pct}%;border-radius:4px;background:${color};"></div>
          </div>
          <p style="margin:0 0 8px;font-size:var(--fs-1, 11px);opacity:.8;">已用 ${MiniChart.num(ex.token_used)} / ${MiniChart.num(ex.token_limit)}（${pct}%）</p>`}
          <p style="margin:0;">额度用完后会自动回到你原等级（${T(me.level_name)}）可用的模型范围，不影响你已创建的密钥。</p>
        </div>
      </details>`;
  }

  return { balanceWarn, extraCard };
})();
