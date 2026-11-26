/* ============================================================
   管理后台 · 用户 · 「额度互转」弹窗（赠送额 ↔ 充值额）
   2026-11-27 新增。从 admin-user-billing.js 体系新增一个独立分片，
   不并入 adjust 弹窗：转换的语义是「总额不变、只改归属」，
   与充值/赠送/扣减（总额会变）完全不同，混在一起最容易误操作。

   业务规则（与后端 internal/app/balanceconvert.go 一一对应）：
     · 双向支持：赠送→充值（转正，去掉过期限制）/ 充值→赠送（加有效期）
     · 金额可指定部分，默认填满当前可转金额
     · 只能转**未过期**的赠送额（过期即失效，不可复活）
     · 总余额不变，流水写一条 type=convert 的审计记录

   依赖：common.js（App.modal / App.flash）、api.js、
         admin-user-billing-util.js（money）
   ============================================================ */
'use strict';

const AdminUserBillingConvert = (() => {
  const { money } = AdminUserBillingUtil;

  /** 取某方向下的「可转上限」 */
  function maxOf(u, dir) {
    const balance = +u.balance || 0;
    const granted = +u.granted_balance || 0;
    const topup = Math.max(0, balance - granted);
    return dir === 'grant_to_topup' ? granted : topup;
  }

  /**
   * 打开互转弹窗
   *
   * @param {object} u   用户行（需 id / username / balance / granted_balance）
   * @param {object} ctx 用户页注入的上下文 { apiErr, reload }
   */
  function openConvert(u, ctx) {
    let dir = 'grant_to_topup';
    const balance = +u.balance || 0;
    const granted = +u.granted_balance || 0;
    const topup = Math.max(0, balance - granted);

    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>额度互转 · ${App.esc(u.username)}</h3>
        <p class="modal-sub">
          总余额 ¥${money(balance)}（赠送 ¥${money(granted)} / 充值 ¥${money(topup)}）
          <br><b>互转不改变总余额</b>，只改变这笔钱算「赠送」还是「充值」。
        </p>
        <form id="cv-form">
          <div class="ff">
            <select name="direction" id="cv-dir">
              <option value="grant_to_topup">赠送 → 充值（转正，不再过期）</option>
              <option value="topup_to_grant">充值 → 赠送（转为带有效期的赠送额）</option>
            </select>
            <label>转换方向</label>
          </div>
          <p class="ff-hint" id="cv-hint"></p>
          <div class="ff">
            <input type="number" name="amount" id="cv-amount" step="any" min="0.000001" required placeholder=" ">
            <label>转换金额（元）</label>
          </div>
          <p class="ff-hint" id="cv-max"></p>
          <div id="cv-expire" style="display:none;">
            <div class="ff">
              <select name="expire_preset" id="cv-expire-preset">
                <option value="7">7天</option>
                <option value="30" selected>30天</option>
                <option value="90">90天</option>
                <option value="180">180天</option>
                <option value="365">365天</option>
              </select>
              <label>新赠送额有效期</label>
            </div>
            <p class="ff-hint">转为赠送后，到期未用完的部分会自动清零。</p>
          </div>
          <div class="ff">
            <input type="text" name="remark" placeholder=" ">
            <label>备注（写入流水）</label>
          </div>
          <p class="ff-hint">例：用户反馈赠送额即将过期，转正</p>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确认转换</button>
          </div>
        </form>
      </div>`);

    const form = document.getElementById('cv-form');
    const dirSel = document.getElementById('cv-dir');
    const amountInput = document.getElementById('cv-amount');
    const hint = document.getElementById('cv-hint');
    const maxHint = document.getElementById('cv-max');
    const expireBox = document.getElementById('cv-expire');

    // 方向切换：刷新提示、金额上限、有效期区块可见性
    function syncDir() {
      dir = dirSel.value;
      const max = maxOf(u, dir);
      amountInput.max = max.toFixed(6);
      // 默认填满可转金额（需求：可指定部分，默认填满）
      amountInput.value = max > 0 ? max.toFixed(6) : '';
      maxHint.textContent = max > 0
        ? `最多可转 ¥${money(max)}（当前${dir === 'grant_to_topup' ? '赠送' : '充值'}余额）`
        : `当前没有可转的${dir === 'grant_to_topup' ? '赠送' : '充值'}余额`;
      hint.textContent = dir === 'grant_to_topup'
        ? '转正后这笔钱变成永久充值额，不再受到期时间限制。'
        : '转为赠送后这笔钱会带上有效期，到期未用完会被清零。';
      expireBox.style.display = dir === 'topup_to_grant' ? 'block' : 'none';
    }
    syncDir();
    dirSel.addEventListener('change', syncDir);

    form.addEventListener('submit', async ev => {
      ev.preventDefault();
      const amount = +amountInput.value;
      if (!(amount > 0)) { App.flash('转换金额必须大于 0', true); return; }
      const max = maxOf(u, dir);
      if (amount > max + 1e-9) { App.flash('转换金额超过可用余额', true); return; }
      const expireDays = dir === 'topup_to_grant'
        ? (parseInt(document.getElementById('cv-expire-preset').value, 10) || 0)
        : 0;
      try {
        const r = await Api.request('/api/admin.php?route=balance_convert', {
          method: 'POST', csrf: true,
          body: {
            uid: +u.id, direction: dir, amount,
            expire_days: expireDays, remark: form.remark.value.trim(),
          },
        });
        close();
        const dirTxt = dir === 'grant_to_topup' ? '赠送转充值' : '充值转赠送';
        App.flash(dirTxt + ' ' + money(r.amount) + ' 元成功，现余额 ¥' + money(r.balance)
          + '（赠送 ¥' + money(r.granted) + ' / 充值 ¥' + money(r.topped_up) + '）');
        ctx.reload();
      } catch (e) { ctx.apiErr(e); }
    });
  }

  return { openConvert };
})();
