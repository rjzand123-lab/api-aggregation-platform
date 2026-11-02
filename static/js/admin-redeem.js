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
          <tr><th>卡密</th><th>面额</th><th>计入</th><th>状态</th><th>批次</th><th>兑换者</th><th>时间</th><th></th></tr>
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
          <select name="kind">
            <option value="0">充值余额（用户自己充的钱）</option>
            <option value="1">赠送余额（扣费时优先扣它）</option>
          </select>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">生成</button>
          </div>
        </form>`);
    document.getElementById('rc-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      try {
        const r = await Api.request('/api/admin.php?route=redeem_create', {
          method: 'POST', csrf: true,
          body: { amount: +f.amount.value, count: +f.count.value, kind: +f.kind.value },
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
