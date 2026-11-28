/* ============================================================
   钱包页「卡密兑换」卡片（user/wallet.html）
   输入卡密 → POST ?route=wallet_redeem → 成功后刷新钱包数据。

   独立成文件：兑换是独立业务单元（有自己的输入校验与接口），
   留在 user-wallet.js 里既拉高行数又混职责。

   后端：internal/app 的 RedeemTry（见 wiki 记忆「卡密兑换」相关条目）。
   依赖：window.WalletCtx（user-wallet-ctx.js 挂载，必须在本文件之前加载）。
   ============================================================ */
'use strict';

window.WalletRedeem = (() => {
  const { money, apiErr } = window.WalletCtx;

  /* 卡片 HTML */
  function card() {
    return `
      <div class="card">
        <h2>💰 卡密兑换</h2>
        <div class="row-actions">
          <input type="text" id="rd-code" placeholder="RDM-XXXX-XXXX-XXXX" style="flex:1;min-width:0;padding:8px 12px;">
          <button class="btn primary" id="rd-go">兑换</button>
        </div>
        <p class="hint">兑换所得优先用于扣费；赠送余额会先于充值余额消耗。</p>
      </div>`;
  }

  /**
   * 绑定兑换按钮
   * @param {Function} onDone 兑换成功后的回调（刷新整页数据）
   */
  function bind(onDone) {
    const btn = document.getElementById('rd-go');
    const input = document.getElementById('rd-code');
    if (!btn || !input) return;

    btn.addEventListener('click', () => {
      const code = input.value.trim();
      if (!code) return App.flash('请输入卡密', true);
      Api.call('/api/user.php?route=wallet_redeem', { method: 'POST', body: { code }, csrf: true })
        .then(r => {
          App.flash('兑换成功，到账 ¥' + money(r.amount, 2));
          if (typeof onDone === 'function') onDone();
        })
        .catch(apiErr);
    });
  }

  return { card, bind };
})();
