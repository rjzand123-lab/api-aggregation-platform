/* ============================================================
   个人中心 · 我的钱包（user/wallet.html）
   余额与消费统计、卡密兑换、密钥消费封顶、余额流水（按天汇总/全部明细可切换）
   当天明细弹窗在 user-wallet-dialogs.js（经 WalletCtx 复用本文件工具）
   ============================================================ */
'use strict';

/* 共享工具由 user-wallet-ctx.js 先行挂载（必须在本文件之前加载）。
 *
 * 为什么不能在这里定义：wallet.html 里的 -checkin / -redeem 片段会在顶层
 * 立即解构 window.WalletCtx，它们必须能看到已定义的值。曾经 WalletCtx
 * 定义在本文件、片段却先加载，两个片段当场 TypeError → 签到卡片永远
 * 停在「加载中…」、卡密兑换整块消失（见 user-wallet-ctx.js 文件头）。
 */
const { T, money, typeName, apiErr } = window.WalletCtx;


/* 单条流水行（全部明细表 + 当天明细弹窗共用）；shortTime 时只显示时分秒 */
function logRow(l, shortTime) {
  const t = shortTime ? String(l.created_at).slice(11, 19) : String(l.created_at);
  return `<tr>
    <td>${T(t)}</td>
    <td>${T(typeName[l.type] || l.type)}</td>
    <td class="${l.amount < 0 ? 'muted' : ''}">${l.amount < 0 ? '' : '+'}${money(l.amount)}</td>
    <td>${money(l.balance_after)}</td>
    <td>${T(l.model || '—')}</td>
    <td class="muted">${l.prompt_tokens}/${l.completion_tokens}/${l.cached_tokens}</td>
    <td class="muted">${T(l.remark || '')}${partTag(l)}</td>
  </tr>`;
}
window.WalletCtx.logRow = logRow;

/**
 * 「本次动的是赠送还是充值」标注（2026-11-27 新增）
 *
 * 为什么需要：流水原本只显示总变动额，用户看到 -0.62 不知道扣的是哪部分钱，
 * 遇到「赠送快到期」的困惑时无法自查。后端 balance_logs.grant_part 已记了
 * 本次涉及的赠送金额，这里据此渲染：
 *   - grant_part 与 amount 同额 → 全额动的是赠送
 *   - grant_part 为 0         → 全额动的是充值
 *   - 介于两者之间            → 先扣赠送、不足再扣充值（拆分显示）
 * 转换流水（type=convert，amount=0）不适用本规则，直接跳过。
 */
function partTag(l) {
  const amt = Math.abs(+l.amount || 0);
  const gp = Math.abs(+l.grant_part || 0);
  if (amt <= 0 || l.type === 'convert') return '';
  let txt;
  if (gp >= amt - 1e-9) txt = '赠送';
  else if (gp <= 1e-9) txt = '充值';
  else txt = `赠送 ${money(gp, 4)} + 充值 ${money(amt - gp, 4)}`;
  return ` <span class="muted" style="font-size:11px;">（${T(txt)}）</span>`;
}

(async () => {
  let me;
  try {
    me = await UserCommon.getMe();
  } catch (e) {
    const v = document.getElementById('app-view');
    if (v) v.innerHTML = '<p class="empty">请先登录</p>';
    return;
  }
  UserCommon.bindLogout();
  const topUser = document.getElementById('top-user');
  if (topUser) topUser.textContent = me.username;

  const view = document.getElementById('app-view');
  let mode = 'summary';
  let page = 1;
  try { mode = localStorage.getItem('apigw-wallet-mode') || 'summary'; } catch (e) {}

  function setMode(m) {
    mode = m;
    page = 1;
    try { localStorage.setItem('apigw-wallet-mode', m); } catch (e) {}
    load();
  }

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/user.php?route=wallet&mode=' + mode + '&page=' + page); } catch (e) { return apiErr(e); }
    view.innerHTML = `
      <div class="view-head"><h2>我的钱包</h2></div>
      <div class="stats">
        <div class="stat"><div class="num">¥${money(d.balance, 2)}</div><div class="label">当前余额</div></div>
        <div class="stat"><div class="num">¥${money(d.granted, 2)}</div><div class="label">其中赠送</div></div>
        <div class="stat"><div class="num">¥${money(d.topped_up, 2)}</div><div class="label">充值余额</div></div>
      </div>
      <!-- 第一排：两张无表格的短卡片并排（宽屏两列，窄屏自动单列） -->
      <div class="grid-2">
        <div class="card">
          <h2>🎁 每日签到</h2>
          <div id="checkin-box" style="display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;">
            <div style="color:var(--ink-dim);font-size:13px;">加载签到状态…</div>
          </div>
        </div>
        ${window.WalletBalanceApi ? window.WalletBalanceApi.card() : ''}
      </div>

      <!-- 额度包：整行（多批次需要横向空间并排展示） -->
      <div id="grants-box" class="card">
        <h2>🎫 我的额度包</h2>
        <p class="hint" style="margin:0;">加载中…</p>
      </div>

      <!-- 购买商品已提成独立页面（2026-12-04）：/user/shop.html
           原来是这里的一块卡片，夹在签到/额度包/消费统计中间，
           用户根本找不到入口。购买是浏览→比较→决策的完整流程，
           值得独占一屏，所以这里只留一个跳转入口。 -->
      <div class="card" style="display:flex;align-items:center;justify-content:space-between;gap:14px;flex-wrap:wrap;">
        <div>
          <h2 style="margin-bottom:4px;">购买商品</h2>
          <p class="hint" style="margin:0;">额度包与余额充值，按需购买，用完再买。</p>
        </div>
        <a class="btn primary" href="/user/shop.html" style="text-decoration:none;">前往购买</a>
      </div>

      <!-- 含表格的卡片一律整行：表格有最小内容宽（th nowrap），
           塞进双栏会被压窄成「横向滚动的半张表」，比纵向堆叠更难看。
           「消费统计」整块由 user-wallet-spend-tiers.js 渲染（含消费去向）。 -->
      ${window.WalletSpendTiers ? window.WalletSpendTiers.card(d.spent) : ''}

      ${window.WalletRedeem ? window.WalletRedeem.card() : ''}

      <div class="card">
        <h2>🧾 余额流水</h2>
        <div class="row-actions">
          <button type="button" class="btn sm ${mode === 'summary' ? 'primary' : 'ghost'}" id="mode-summary">按天汇总</button>
          <button type="button" class="btn sm ${mode === 'detail' ? 'primary' : 'ghost'}" id="mode-detail">全部明细</button>
        </div>
        <div id="log-wrap"></div>
        <div class="pager" id="pager"></div>
      </div>`;

    if (window.WalletBalanceApi) window.WalletBalanceApi.bind();

    // 消费去向（按档位拆 + 跨档加价说明）：模块缺失或数据为空都只是不显示，
    // 不影响钱包页其余内容——这块是「解释性信息」，不该成为故障点。
    if (window.WalletSpendTiers) {
      window.WalletSpendTiers.render(document.getElementById('spend-tiers-box'), d.spend_tiers);
    }

    // 额度包卡片：异步挂载，失败只影响该卡片，不打断钱包页其余内容。
    //
    // 注意这里不能只判 window.WalletGrants 就静默跳过：脚本缺失/缓存旧版时
    // 卡片会永远停在「加载中…」，用户完全不知道发生了什么（实测踩过）。
    // 取不到模块就把占位文字换成明确的失败提示，至少能看出「这里坏了」。
    const grantsBox = document.getElementById('grants-box');
    if (window.WalletGrants) {
      window.WalletGrants.mount(grantsBox);
    } else if (grantsBox) {
      grantsBox.innerHTML = '<h2>🎫 我的额度包</h2>' +
        '<p class="hint" style="margin:0;">额度包模块未加载，请强制刷新页面（Ctrl+Shift+R）后重试。</p>';
    }

    // 购买商品：异步挂载，失败只影响该卡片，不打断钱包页其余内容。
    // 到账回调传 load：充值类商品成功后余额变了，统计条要跟着变。
    //
    // 与额度包同样的处理：脚本缺失时把占位换成明确提示，
    // 不能静默跳过——那样卡片会永远停在「加载中…」，用户完全不知道发生了什么。
    // 购买商品已迁到独立页面 /user/shop.html（2026-12-04），
    // 钱包页只保留跳转入口，不再挂载商品模块。

    // 每日签到卡片：由 user-wallet-checkin.js 独立渲染（含签到交互）。
    if (window.WalletCheckin) {
      window.WalletCheckin.mount(document.getElementById('checkin-box'), load);
    }

    // 卡密兑换：由 user-wallet-redeem.js 独立处理（含输入校验与成功刷新）
    if (window.WalletRedeem) window.WalletRedeem.bind(load);

    document.getElementById('mode-summary').addEventListener('click', () => setMode('summary'));
    document.getElementById('mode-detail').addEventListener('click', () => setMode('detail'));

    const wrap = document.getElementById('log-wrap');
    if (mode === 'summary') {
      wrap.innerHTML = `
        <table>
          <tr><th>日期</th><th>请求次数</th><th>消费(元)</th><th>入账(元)</th><th>总笔数</th></tr>
          <tbody>${(d.days || []).map(row => `
            <tr class="day-row" data-date="${T(row.d)}" title="点击查看当天明细">
              <td><b>${T(row.d)}</b></td>
              <td>${row.req_count}</td>
              <td class="${row.spent > 0 ? '' : 'muted'}">${money(row.spent)}</td>
              <td class="${row.income > 0 ? '' : 'muted'}">${money(row.income)}</td>
              <td class="muted">${row.total_count}</td>
            </tr>`).join('') || '<tr><td colspan="5" class="empty">还没有流水</td></tr>'}</tbody>
        </table>`;
      wrap.querySelectorAll('.day-row').forEach(tr => tr.addEventListener('click', () => window.WalletCtx.openDay(tr.dataset.date)));
    } else {
      wrap.innerHTML = `
        <table>
          <tr><th>时间</th><th>类型</th><th>变动</th><th>变动后</th><th>模型</th><th>token(入/出/缓存)</th><th>说明</th></tr>
          <tbody>${(d.logs || []).map(l => logRow(l)).join('') || '<tr><td colspan="7" class="empty">还没有流水</td></tr>'}</tbody>
        </table>`;
    }
    renderPager(d.page, d.pages);
  }

  function renderPager(cur, pages) {
    const el = document.getElementById('pager');
    if (!pages || pages <= 1) { el.innerHTML = ''; return; }
    let html = '';
    for (let i = 1; i <= pages; i++) {
      html += i === cur ? '<b>' + i + '</b>' : '<a href="#" data-p="' + i + '">' + i + '</a>';
    }
    el.innerHTML = html;
    el.querySelectorAll('[data-p]').forEach(a => a.addEventListener('click', ev => {
      ev.preventDefault();
      page = +a.dataset.p;
      load();
    }));
  }

  await load();
})();
