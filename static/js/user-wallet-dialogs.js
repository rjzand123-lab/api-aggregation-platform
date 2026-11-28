/* ============================================================
   个人中心 · 钱包 · 当天流水明细弹窗（user/wallet.html 按天汇总点击打开）
   工具函数从 window.WalletCtx 取（user-wallet-ctx.js 挂载），
   其中 logRow 由 user-wallet.js 补挂 —— 故本文件必须排在它之后加载。
   ============================================================ */
'use strict';

(() => {
  const { T, money, typeName, logRow, apiErr } = window.WalletCtx;

  window.WalletCtx.openDay = function (date) {
    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>${T(date)} 流水明细</h3>
        <p class="modal-sub">按时间倒序；「变动」即每条记录的花费/入账金额（每次请求 = 一条消费）</p>
        <div id="day-log-body"><div class="loading">加载中…</div></div>
        <div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div>
      </div>`);
    const body = document.getElementById('day-log-body');

    const render = async p => {
      body.innerHTML = '<div class="loading">加载中…</div>';
      let d;
      try {
        d = await Api.call('/api/user.php?route=wallet_day&date=' + encodeURIComponent(date) + '&page=' + p);
      } catch (e) {
        body.innerHTML = '<p class="empty">' + T(e.message || '加载失败') + '</p>';
        return;
      }
      body.innerHTML = `
        <table>
          <tr><th>时间</th><th>类型</th><th>变动</th><th>变动后</th><th>模型</th><th>token(入/出/缓存)</th><th>说明</th></tr>
          <tbody>${(d.logs || []).map(l => logRow(l, true)).join('') || '<tr><td colspan="7" class="empty">当天还没有记录</td></tr>'}</tbody>
        </table>
        <div class="pager">
          ${d.page > 1 ? '<a href="#" data-dp="' + (d.page - 1) + '">上一页</a>' : ''}
          <b>${d.page}/${d.pages}</b>
          ${d.page < d.pages ? '<a href="#" data-dp="' + (d.page + 1) + '">下一页</a>' : ''}
        </div>`;
      body.querySelectorAll('[data-dp]').forEach(a => a.addEventListener('click', ev => {
        ev.preventDefault();
        render(+a.dataset.dp);
      }));
    };
    render(1);
  };
})();
