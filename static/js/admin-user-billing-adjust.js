/* ============================================================
   管理后台 · 用户 · 「调整余额」弹窗
   本文件从 admin-user-billing.js 拆出，原文件超 200 行硬上限。
   职责：充值 / 赠送 / 扣减三个操作共用同一个弹窗（表单 + 有效期区块 +
         提交），提交后写余额流水并刷新用户列表。
   依赖：common.js（App.modal / App.flash）、api.js、
         admin-user-billing-util.js（money / expireDaysOf）
   ============================================================ */
'use strict';

const AdminUserBillingAdjust = (() => {
  const { money, expireDaysOf } = AdminUserBillingUtil;

  /**
   * 调整余额：充值 / 赠送 / 扣减
   *
   * @param {object} u     用户行（需 id / username / balance / granted_balance）
   * @param {string} [preset] 预选操作（recharge / grant / reduce）
   * @param {object} ctx   用户页注入的上下文 { apiErr, reload }
   *
   * 为什么要 preset（2026-11-24）：扣减原先只是下拉框第三项，用户反馈
   * 「找不到扣减入口」。现在用户弹窗里拆出独立按钮，点击后直接把下拉
   * 预选到目标操作，但仍保留切换能力——一个弹窗覆盖三种操作，不重复实现。
   */
  function openAdjust(u, preset, ctx) {
    const action = ['recharge', 'grant', 'reduce'].includes(preset) ? preset : 'recharge';
    // 扣减时把「赠送优先」的后果说清楚：管理员最容易在这里误判
    // （以为扣的是充值余额，实际先吃赠送额）。
    const reduceNote = action === 'reduce'
      ? `<p class="modal-sub" style="margin-top:-4px;">
           扣减按<b>先赠送、后充值</b>的顺序扣：赠送余额 ¥${money(u.granted_balance)} 会被优先吃掉，
           余额不会扣成负数。${+u.granted_balance > 0 ? '<b>该用户有赠送余额，本次会先扣它。</b>' : ''}
         </p>`
      : '';
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>${action === 'reduce' ? '扣减余额' : '调整余额'} · ${App.esc(u.username)}</h3>
        <p class="modal-sub">当前余额 ¥${money(u.balance)}（其中赠送 ¥${money(u.granted_balance)}）</p>
        ${reduceNote}
        <form id="adj-form">
          <div class="ff">
            <select name="action">
              <option value="recharge"${action === 'recharge' ? ' selected' : ''}>充值（计入充值余额）</option>
              <option value="grant"${action === 'grant' ? ' selected' : ''}>赠送（计入赠送余额）</option>
              <option value="reduce"${action === 'reduce' ? ' selected' : ''}>扣减（优先扣赠送）</option>
            </select>
            <label>操作</label>
          </div>
          <div class="ff">
            <input type="number" name="amount" step="any" min="0.000001" required placeholder=" ">
            <label>金额（元）</label>
          </div>
          <p class="ff-hint">例：50 或 0.1</p>
          <div id="expire-section" style="display:none;">
            <div class="ff">
              <select name="expire_preset">
                <option value="0">永久有效</option>
                <option value="7">7天</option>
                <option value="30">30天</option>
                <option value="90">90天</option>
                <option value="180">180天</option>
                <option value="365">365天</option>
                <option value="custom">自定义...</option>
              </select>
              <label>赠送有效期</label>
            </div>
            <input type="date" name="expire_date" id="expire-date-input" style="display:none;margin-top:8px;">
          </div>
          <div class="ff">
            <input type="text" name="remark" placeholder=" ">
            <label>备注（写入流水）</label>
          </div>
          <p class="ff-hint">例：9 月预付款</p>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确认</button>
          </div>
        </form>
      </div>`);
    const actionSelect = document.querySelector('#adj-form select[name="action"]');
    const expireSection = document.getElementById('expire-section');
    const expirePreset = document.querySelector('#adj-form select[name="expire_preset"]');
    const expireDateInput = document.getElementById('expire-date-input');
    // 同步有效期区块的可见性。
    // 必须在初始化时调用一次：预选 grant 时该区块默认是 display:none，
    // 不主动同步就会出现「选了赠送却看不到有效期」的死角。
    const syncExpire = () => {
      expireSection.style.display = actionSelect.value === 'grant' ? 'block' : 'none';
    };
    syncExpire();
    actionSelect.addEventListener('change', syncExpire);
    expirePreset.addEventListener('change', () => {
      expireDateInput.style.display = expirePreset.value === 'custom' ? 'block' : 'none';
    });
    document.getElementById('adj-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      const expireDays = expireDaysOf(f);
      try {
        const r = await Api.request('/api/admin.php?route=balance_adjust', {
          method: 'POST', csrf: true,
          body: {
            uid: +u.id, action: f.action.value, amount: +f.amount.value,
            remark: f.remark.value.trim(), expire_days: expireDays,
          },
        });
        close();
        // 提示语用中文动作名：原先直接拼 f.action.value，会显示成
        // 「已调整，reduce 1.0000 元」这种半英半中的句子。
        const actTxt = { recharge: '已充值', grant: '已赠送', reduce: '已扣减' }[f.action.value] || '已调整';
        App.flash(actTxt + ' ' + money(Math.abs(+r.changed || 0)) + ' 元，现余额 ¥' + money(r.balance));
        ctx.reload();
      } catch (e) { ctx.apiErr(e); }
    });
  }

  return { openAdjust };
})();
