/* ============================================================
   钱包页「每日签到」卡片（user/wallet.html）
   独立成文件：签到是独立业务单元（有自己的接口、状态机与按钮交互），
   留在 user-wallet.js 里会让主文件越过 200 行上限并混两个职责。

   依赖：window.WalletCtx（user-wallet-ctx.js 挂载，必须在本文件之前加载）
        本文件在顶层立即解构它，所以加载顺序错了会整块抛 TypeError。
   接口：?route=checkin_status（查状态）、?route=checkin（签到）
   ============================================================ */
'use strict';

window.WalletCheckin = (() => {
  const { money, apiErr } = window.WalletCtx;

  /**
   * 挂载签到卡片
   * @param {HTMLElement} box  容器（#checkin-box）
   * @param {Function} onDone  签到成功后的回调（用于刷新整页数据）
   */
  async function mount(box, onDone) {
    if (!box) return;
    let st;
    try {
      st = await Api.call('/api/user.php?route=checkin_status');
    } catch (e) {
      box.innerHTML = '<div class="hint">签到状态加载失败</div>';
      return;
    }

    if (!st.enabled) {
      box.innerHTML = '<div class="hint">每日签到暂未开启，敬请期待</div>';
      return;
    }

    if (st.done) {
      box.innerHTML = `<div style="color:var(--ink-dim);font-size:var(--fs-1, 12px);">今日已签到，获得 <b style="color:var(--primary);">¥${money(st.amount, 2)}</b>，明天再来吧～</div>
        <span class="badge ok">✓ 已签到</span>`;
      return;
    }

    const [rmin, rmax] = st.range || [0, 0];
    box.innerHTML = `<div style="color:var(--ink-dim);font-size:var(--fs-1, 12px);">签到领随机余额（¥${money(rmin, 2)} ~ ¥${money(rmax, 2)}），每天一次</div>
      <button type="button" class="btn primary" id="checkin-go">立即签到</button>`;

    document.getElementById('checkin-go').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = '签到中…';
      try {
        const r = await Api.call('/api/user.php?route=checkin', { method: 'POST', csrf: true });
        App.flash('签到成功，到账 ¥' + money(r.amount, 2));
        if (typeof onDone === 'function') onDone();
      } catch (err) {
        btn.disabled = false;
        btn.textContent = '立即签到';
        apiErr(err);
      }
    });
  }

  return { mount };
})();
