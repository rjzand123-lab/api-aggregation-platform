/* ============================================================
   管理后台 · 充值卡密 /「生成卡密」弹窗（admin-redeem-create.js）
   职责：生成卡密的表单、赠送有效期控件联动、生成后展示与复制。
   关联：admin-redeem.js（列表页调用 open，成功后回调 onDone）
   依赖：common.js（App.modal / App.esc / App.flash / App.copyText）、api.js
   ============================================================ */
'use strict';

const RedeemCreate = (() => {
  const money = n => (+n || 0).toFixed(2);
  const T = App.esc;

  /**
   * 打开生成弹窗
   * @param {object} opts { onDone, apiErr }
   */
  function open(opts) {
    const o = opts || {};
    const onDone = o.onDone || (() => {});
    const apiErr = o.apiErr || (e => App.flash(e.message, true));

    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>生成卡密</h3>
        <p class="modal-sub">生成的卡密只在本次弹窗完整展示，也可稍后在列表里查看。</p>
        <form id="rc-form">
          <div class="ff">
            <input type="number" name="amount" step="0.01" min="0.01" required value="50" placeholder=" ">
            <label>面额（元）</label>
          </div>
          <div class="ff">
            <input type="number" name="count" min="1" max="200" required value="5" placeholder=" ">
            <label>张数（1 - 200）</label>
          </div>
          <div class="ff">
            <select name="kind" id="rc-kind">
              <option value="0">充值余额（用户自己充的钱）</option>
              <option value="1">赠送余额（扣费时优先扣它）</option>
            </select>
            <label>计入额度类型</label>
          </div>
          <!-- 赠送金额有效期：只在「赠送余额」时出现——充值余额本来就不会过期。
               数量 + 单位两个控件组合，单位上限按刻度夹紧：
                 秒≤86400 / 分≤1440 / 时≤24 / 天≤3650 / 年≤10
               默认 7 天。0 表示永不过期。 -->
          <div id="rc-expire-wrap" style="display:none;margin-top:4px;">
            <p class="ff-hint" style="margin:0 0 6px;">赠送金额有效期（0 = 永不过期，默认 7 天）</p>
            <div class="ff-row">
              <div class="ff">
                <input type="number" name="expire_value" id="rc-expire-value" min="0" value="7" step="1" placeholder=" ">
                <label>数值</label>
              </div>
              <div class="ff">
                <select name="expire_unit" id="rc-expire-unit">
                  <option value="second">秒（最多 86400）</option>
                  <option value="minute">分钟（最多 1440）</option>
                  <option value="hour">小时（最多 24）</option>
                  <option value="day" selected>天（最多 3650）</option>
                  <option value="year">年（最多 10）</option>
                </select>
                <label>单位</label>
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
        onDone();
      } catch (e) { apiErr(e); }
    });
  }

  /** 生成成功后展示全部卡密（可一键复制） */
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

  return { open };
})();
