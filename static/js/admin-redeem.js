/* ============================================================
   管理后台 · 充值卡密（admin/redeem.html）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  const money = n => (+n || 0).toFixed(2);
  const stBadge = ['<span class="badge on">未用</span>', '<span class="badge mid">已用</span>', '<span class="badge off">作废</span>'];
  let filter = { status: '', batch: '', page: 1 };

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    const q = new URLSearchParams();
    if (filter.status !== '') q.set('status', filter.status);
    if (filter.batch) q.set('batch', filter.batch);
    q.set('page', filter.page);
    let d;
    try { d = await Api.call('/api/admin.php?route=redeem_list&' + q.toString()); } catch (e) { return apiErr(e); }
    const codes = d.codes || [];
    const stat = {};
    (d.stat || []).forEach(s => { stat[+s.status] = { n: +s.n, s: +s.s }; });
    view.innerHTML = `
      <div class="view-head">
        <h2>充值卡密</h2>
        <button class="btn primary" id="rc-add">＋ 生成卡密</button>
      </div>
      <div class="stats">
        <div class="stat"><div class="num">${(stat[0] || { n: 0 }).n}</div><div class="label">未兑换（¥${money((stat[0] || { s: 0 }).s)}）</div></div>
        <div class="stat"><div class="num">${(stat[1] || { n: 0 }).n}</div><div class="label">已兑换（¥${money((stat[1] || { s: 0 }).s)}）</div></div>
        <div class="stat"><div class="num">${(stat[2] || { n: 0 }).n}</div><div class="label">已作废</div></div>
      </div>
      <div class="card">
        <div class="row-actions" style="margin-bottom:10px;">
          <select id="f-status" style="width:auto;padding:6px 10px;">
            <option value="">全部状态</option>
            <option value="0" ${filter.status === '0' ? 'selected' : ''}>未用</option>
            <option value="1" ${filter.status === '1' ? 'selected' : ''}>已用</option>
            <option value="2" ${filter.status === '2' ? 'selected' : ''}>作废</option>
          </select>
          <input type="text" id="f-batch" value="${T(filter.batch)}" placeholder="批次号" style="width:180px;padding:6px 10px;">
          <button class="btn sm ghost" id="f-go">筛选</button>
        </div>
        <table>
          <tr><th>卡密</th><th>面额</th><th>计入</th><th>赠送有效期</th><th>状态</th><th>批次</th><th>兑换者</th><th>时间</th><th></th></tr>
          <tbody id="rows"></tbody>
        </table>
        <p class="empty" id="none" style="${codes.length ? 'display:none;' : ''}">没有符合条件的卡密</p>
        <div class="pager" id="pager"></div>
      </div>`;
    document.getElementById('f-go').addEventListener('click', () => {
      filter = { status: document.getElementById('f-status').value, batch: document.getElementById('f-batch').value.trim(), page: 1 };
      load();
    });
    document.getElementById('rc-add').addEventListener('click', openCreate);
    const tb = document.getElementById('rows');
    tb.innerHTML = codes.map(c => `
      <tr>
        <td><code>${T(c.code)}</code></td>
        <td>¥${money(c.amount)}</td>
        <td class="muted">${+c.kind === 1 ? '赠送' : '充值'}</td>
        <!-- 赠送有效期：只有 kind=1 才有意义，充值余额不过期 -->
        <td class="muted">${+c.kind === 1
          ? (+c.grant_expire_days > 0 ? (+c.grant_expire_days) + ' 天' : '永不过期')
          : '—'}</td>
        <td>${stBadge[+c.status] || '—'}</td>
        <td class="muted">${T(c.batch_no)}</td>
        <td>${T(c.used_by_name || '—')}</td>
        <td class="muted">${T(c.used_at || c.created_at || '')}</td>
        <td>${+c.status === 0 ? '<button class="btn sm danger" data-void="' + c.id + '">作废</button>' : ''}</td>
      </tr>`).join('');
    tb.querySelectorAll('[data-void]').forEach(btn => btn.addEventListener('click', () => {
      App.confirmDialog('作废后该卡密立即失效（未兑换的才作得了废）。', () => {
        Api.call('/api/admin.php?route=redeem_void', { method: 'POST', body: { id: +btn.dataset.void }, csrf: true })
          .then(r => { App.flash('已作废 ' + r.voided + ' 张'); load(); }).catch(apiErr);
      });
    }));
    renderPager(d.page, d.pages);
  }

  function renderPager(page, pages) {
    const el = document.getElementById('pager');
    if (!pages || pages <= 1) { el.innerHTML = ''; return; }
    let html = '';
    for (let i = 1; i <= pages; i++) {
      html += i === page ? '<b>' + i + '</b>' : '<a href="#" data-p="' + i + '">' + i + '</a>';
    }
    el.innerHTML = html;
    el.querySelectorAll('[data-p]').forEach(a => a.addEventListener('click', ev => {
      ev.preventDefault();
      filter.page = +a.dataset.p;
      load();
    }));
  }

  function openCreate() {
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>生成卡密</h3>
        <p class="modal-sub">生成的卡密只在本次弹窗完整展示，也可稍后在列表里查看。</p>
        <form id="rc-form">
          <label>面额（元）</label>
          <input type="number" name="amount" step="0.01" min="0.01" required value="50">
          <label>张数（1 - 200）</label>
          <input type="number" name="count" min="1" max="200" required value="5">
          <label>计入额度类型</label>
          <select name="kind" id="rc-kind">
            <option value="0">充值余额（用户自己充的钱）</option>
            <option value="1">赠送余额（扣费时优先扣它）</option>
          </select>
          <!-- 赠送金额有效期（2026-11-23 第 3 条）：
               只在「赠送余额」时出现——充值余额本来就不会过期。
               数量 + 单位两个控件组合，单位上限按刻度夹紧（见 redeemExpireDaysToUnitDays）：
                 秒≤86400 / 分≤1440 / 时≤24 / 天≤3650 / 年≤10
               默认 7 天（需求指定）。0 天表示永不过期。 -->
          <div id="rc-expire-wrap" style="display:none;margin-top:4px;">
            <label>赠送金额有效期 <span style="font-weight:400;font-size:11px;color:var(--ink-faint);">（0 = 永不过期，默认 7 天）</span></label>
            <div class="row" style="gap:8px;">
              <div style="flex:1;">
                <input type="number" name="expire_value" id="rc-expire-value" min="0" value="7" step="1">
              </div>
              <div style="flex:1;">
                <select name="expire_unit" id="rc-expire-unit">
                  <option value="second">秒（最多 86400）</option>
                  <option value="minute">分钟（最多 1440）</option>
                  <option value="hour">小时（最多 24）</option>
                  <option value="day" selected>天（最多 3650）</option>
                  <option value="year">年（最多 10）</option>
                </select>
              </div>
            </div>
            <p class="fld-hint" id="rc-expire-tip">兑换后按此有效期过期；同一用户的多批赠送各自按自己的有效期到期，互不覆盖。</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">生成</button>
          </div>
        </form>`);
    // 「计入类型」切换时显隐有效期区（充值余额没有过期概念）
    const kindSel = document.getElementById('rc-kind');
    const expireWrap = document.getElementById('rc-expire-wrap');
    const syncExpire = () => {
      if (expireWrap) expireWrap.style.display = +kindSel.value === 1 ? '' : 'none';
    };
    kindSel.addEventListener('change', syncExpire);
    syncExpire();

    // 单位切换时按刻度夹紧输入值（后端也会夹，这里只是即时反馈）
    const LIMIT = { second: 86400, minute: 1440, hour: 24, day: 3650, year: 10 };
    const valEl = document.getElementById('rc-expire-value');
    const unitEl = document.getElementById('rc-expire-unit');
    const tipEl = document.getElementById('rc-expire-tip');
    const clampVal = () => {
      const max = LIMIT[unitEl.value] || 3650;
      let v = parseInt(valEl.value, 10);
      if (!Number.isFinite(v) || v < 0) v = 0;
      if (v > max) { v = max; valEl.value = String(max); }
      if (tipEl) {
        tipEl.textContent = v === 0
          ? '0 = 永不过期（该批赠送不会自动清零）。'
          : '兑换后按此有效期过期；同一用户的多批赠送各自按自己的有效期到期，互不覆盖。';
      }
    };
    unitEl.addEventListener('change', clampVal);
    valEl.addEventListener('input', clampVal);
    clampVal();

    document.getElementById('rc-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      const kind = +f.kind.value;
      const body = { amount: +f.amount.value, count: +f.count.value, kind };
      if (kind === 1) {
        body.expire_value = +f.expire_value.value || 0;
        body.expire_unit = f.expire_unit.value;
      }
      try {
        const r = await Api.request('/api/admin.php?route=redeem_create', {
          method: 'POST', csrf: true, body,
        });
        close();
        showCodes(r);
        load();
      } catch (e) { apiErr(e); }
    });
  }

  function showCodes(r) {
    App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>已生成 ${r.count} 张 · ¥${money(r.amount)}</h3>
        <p class="modal-sub">批次号 ${T(r.batch_no)}（点下方按钮复制全部）</p>
        <textarea readonly rows="${Math.min(r.codes.length + 1, 14)}" style="width:100%;font-family:var(--mono);">${T(r.codes.join('\n'))}</textarea>
        <div class="modal-actions">
          <button class="btn ghost" id="cp-all">复制全部</button>
          <button class="btn primary" data-close>完成</button>
        </div>
      </div>`);
    document.getElementById('cp-all').addEventListener('click', () => App.copyText(r.codes.join('\n')));
  }

  await load();
})();
