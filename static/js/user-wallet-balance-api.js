/* ============================================================
   钱包页「余额接口」卡片（user/wallet.html）
   展示挂件/客户端用的 DeepSeek 兼容余额地址，并提供复制按钮。

   独立成文件：这是纯展示+复制交互的小部件，与钱包数据流无关，
   留在 user-wallet.js 里既拉高行数又混职责。

   接口形状见 internal/app/balance.go（BalanceAPIPayload）。
   ============================================================ */
'use strict';

window.WalletBalanceApi = (() => {
  const T = s => App.esc(String(s == null ? '' : s));

  /* 余额接口地址（与页面同源，避免硬编码域名） */
  function url() {
    return location.protocol + '//' + location.host + '/v1/user/balance';
  }

  /* 卡片 HTML */
  function card() {
    return `
      <div class="card">
        <h2>🔑 余额接口</h2>
        <p class="muted" style="margin:0 0 8px;">挂件/客户端查钱包余额：</p>
        <code id="bal-api" style="display:block;word-break:break-all;font-size:var(--fs-1, 12px);">${T(url())}</code>
        <div class="row-actions" style="margin-top:8px;">
          <button type="button" class="btn sm ghost" id="bal-copy">复制地址</button>
        </div>
      </div>`;
  }

  /* 绑定复制按钮（必须在卡片 HTML 插入 DOM 之后调用） */
  function bind() {
    const btn = document.getElementById('bal-copy');
    if (!btn) return;
    btn.addEventListener('click', () => {
      App.copyText(url());
      App.flash('已复制余额接口');
    });
  }

  return { card, bind, url };
})();
