/* ============================================================
   个人中心 · 我的钱包（user/wallet.html）
   余额与消费统计、卡密兑换、密钥消费封顶、余额流水（按天汇总/全部明细可切换）
   当天明细弹窗在 user-wallet-dialogs.js（经 WalletCtx 复用本文件工具）
   ============================================================ */
'use strict';

/* 弹窗文件复用的共享工具（同步挂载，dialogs 文件可安全读取） */
window.WalletCtx = {
  T: App.esc,
  money: (n, d = 4) => (+n || 0).toFixed(d),
  typeName: { recharge: '充值', grant: '赠送', consume: '消费', redeem: '卡密兑换', adjust: '调整', convert: '额度转换' },
  apiErr: e => App.flash(e.message, true),
};
const { T, money, typeName, apiErr } = window.WalletCtx;

const balanceApi = location.protocol + '//' + location.host + '/v1/user/balance';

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
        <div class="card">
          <h2>🔑 余额接口</h2>
          <p class="muted" style="margin:0 0 8px;">挂件/客户端查钱包余额：</p>
          <code id="bal-api" style="display:block;word-break:break-all;font-size:12px;">${T(balanceApi)}</code>
          <div class="row-actions" style="margin-top:8px;">
            <button type="button" class="btn sm ghost" id="bal-copy">复制地址</button>
          </div>
        </div>
      </div>

      <!-- 额度包：整行（多批次需要横向空间并排展示） -->
      <div id="grants-box" class="card">
        <h2>🎫 我的额度包</h2>
        <p class="hint" style="margin:0;">加载中…</p>
      </div>

      <!-- 含表格的卡片一律整行：表格有最小内容宽（th nowrap），
           塞进双栏会被压窄成「横向滚动的半张表」，比纵向堆叠更难看。 -->
      <div class="card">
        <h2>📊 消费统计</h2>
        <table>
          <tr><th></th><th>累计</th><th>今日</th><th>本月</th></tr>
          <tr><td>消费总额(元)</td><td>${money(d.spent.total)}</td><td>${money(d.spent.today)}</td><td>${money(d.spent.month)}</td></tr>
          <tr><td>未命中缓存(元)</td><td>${money(d.spent.total_uncached_cost)}</td><td>${money(d.spent.today_uncached_cost)}</td><td>${money(d.spent.month_uncached_cost)}</td></tr>
          <tr><td>命中缓存(元)</td><td>${money(d.spent.total_hit_cost)}</td><td>${money(d.spent.today_hit_cost)}</td><td>${money(d.spent.month_hit_cost)}</td></tr>
          <tr><td>输出(元)</td><td>${money(d.spent.total_output_cost)}</td><td>${money(d.spent.today_output_cost)}</td><td>${money(d.spent.month_output_cost)}</td></tr>
        </table>
        <p class="hint" style="margin:8px 0 0;">分项按当前费率估算并与消费总额对齐。</p>
      </div>

      <div class="card">
        <h2>💰 卡密兑换</h2>
        <div class="row-actions">
          <input type="text" id="rd-code" placeholder="RDM-XXXX-XXXX-XXXX" style="flex:1;min-width:0;padding:8px 12px;">
          <button class="btn primary" id="rd-go">兑换</button>
        </div>
        <p class="hint">兑换所得优先用于扣费；赠送余额会先于充值余额消耗。</p>
      </div>

      <div class="card">
        <h2>🧾 余额流水</h2>
        <div class="row-actions">
          <button type="button" class="btn sm ${mode === 'summary' ? 'primary' : 'ghost'}" id="mode-summary">按天汇总</button>
          <button type="button" class="btn sm ${mode === 'detail' ? 'primary' : 'ghost'}" id="mode-detail">全部明细</button>
        </div>
        <div id="log-wrap"></div>
        <div class="pager" id="pager"></div>
      </div>`;

    document.getElementById('bal-copy').addEventListener('click', () => { App.copyText(balanceApi); App.flash('已复制余额接口'); });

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

    // 每日签到卡片
    (async () => {
      const box = document.getElementById('checkin-box');
      let st;
      try { st = await Api.call('/api/user.php?route=checkin_status'); } catch (e) { box.innerHTML = '<div class="hint">签到状态加载失败</div>'; return; }
      if (!st.enabled) { box.innerHTML = '<div class="hint">每日签到暂未开启，敬请期待</div>'; return; }
      if (st.done) {
        box.innerHTML = `<div style="color:var(--ink-dim);font-size:13px;">今日已签到，获得 <b style="color:var(--primary);">¥${money(st.amount, 2)}</b>，明天再来吧～</div>
          <span class="badge ok">✓ 已签到</span>`;
        return;
      }
      const [rmin, rmax] = st.range || [0, 0];
      box.innerHTML = `<div style="color:var(--ink-dim);font-size:13px;">签到领随机余额（¥${money(rmin, 2)} ~ ¥${money(rmax, 2)}），每天一次</div>
        <button type="button" class="btn primary" id="checkin-go">立即签到</button>`;
      document.getElementById('checkin-go').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true; btn.textContent = '签到中…';
        try {
          const r = await Api.call('/api/user.php?route=checkin', { method: 'POST', csrf: true });
          App.flash('签到成功，到账 ¥' + money(r.amount, 2));
          load();
        } catch (err) {
          btn.disabled = false; btn.textContent = '立即签到';
          apiErr(err);
        }
      });
    })();

    document.getElementById('rd-go').addEventListener('click', () => {
      const code = document.getElementById('rd-code').value.trim();
      if (!code) return App.flash('请输入卡密', true);
      Api.call('/api/user.php?route=wallet_redeem', { method: 'POST', body: { code }, csrf: true })
        .then(r => { App.flash('兑换成功，到账 ¥' + money(r.amount, 2)); load(); })
        .catch(apiErr);
    });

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
