/* ============================================================
   管理后台 · 系统设置（admin/settings.html）
   会话安全：管理端/个人中心各自独立的空闲超时（分钟，0=不限制）
   营销激励：注册赠额 + 每日签到（配置存 settings 表）
   写入口仅限管理员会话 + CSRF
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;

  let d;
  try { d = await Api.call('/api/admin.php?route=session_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  let m;
  try { m = await Api.call('/api/admin.php?route=marketing_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }

  view.innerHTML = `
    <div class="view-head"><h2>系统设置</h2></div>
    <div class="card" style="padding:18px 20px;max-width:540px;margin-bottom:16px;">
      <b>会话安全</b>
      <p style="margin:8px 0 14px;font-size:12.5px;color:var(--ink-dim);line-height:1.7;">
        管理端与个人中心各自独立的会话空闲超时：超过设定分钟数没有任何操作即自动登出
        （<b>0 = 不限制</b>，默认）。适用于共用电脑或公网环境，降低会话被他人继续使用的风险。
      </p>
      <form id="idle-form" style="display:flex;gap:10px;align-items:flex-end;">
        <div style="flex:1;">
          <label>空闲超时（分钟）</label>
          <input type="number" name="minutes" min="0" max="10080" value="${+d.idle_timeout}" required>
        </div>
        <button class="btn primary" type="submit">保存</button>
      </form>
    </div>

    <div class="card" style="padding:18px 20px;max-width:540px;">
      <b>营销激励</b>
      <p style="margin:8px 0 14px;font-size:12.5px;color:var(--ink-dim);line-height:1.7;">
        注册赠额：新用户注册成功后自动入账（计入赠送余额，扣费优先扣赠送）。<b>0 = 不送。</b><br>
        每日签到：登录用户在「我的钱包」页每日可签到一次，金额在设置区间内随机。
      </p>
      <form id="marketing-form" style="display:grid;gap:12px;">
        <div>
          <label>注册赠额（元）</label>
          <input type="number" name="signup_bonus" min="0" max="1000" step="0.01" value="${m.signup_bonus}">
        </div>
        <div style="display:flex;gap:16px;align-items:center;">
          <label style="display:flex;align-items:center;gap:6px;margin:0;">
            <input type="checkbox" name="checkin_enabled" ${m.checkin_enabled ? 'checked' : ''}>
            开启每日签到
          </label>
        </div>
        <div style="display:flex;gap:10px;">
          <div style="flex:1;">
            <label>签到金额下限（元）</label>
            <input type="number" name="checkin_min" min="0" max="100" step="0.01" value="${m.checkin_min}">
          </div>
          <div style="flex:1;">
            <label>签到金额上限（元）</label>
            <input type="number" name="checkin_max" min="0" max="100" step="0.01" value="${m.checkin_max}">
          </div>
        </div>
        <button class="btn primary" type="submit">保存营销激励</button>
      </form>
    </div>`;

  document.getElementById('idle-form').addEventListener('submit', async e => {
    e.preventDefault();
    try {
      await Api.call('/api/admin.php?route=session_set', { method: 'POST', body: { idle_timeout: +e.target.minutes.value }, csrf: true });
      App.flash('已保存');
    } catch (err) { AdminCommon.apiErr(err); }
  });

  document.getElementById('marketing-form').addEventListener('submit', async e => {
    e.preventDefault();
    const f = e.target;
    try {
      await Api.call('/api/admin.php?route=marketing_set', {
        method: 'POST',
        body: {
          signup_bonus: +f.signup_bonus.value,
          checkin_enabled: f.checkin_enabled.checked ? 1 : 0,
          checkin_min: +f.checkin_min.value,
          checkin_max: +f.checkin_max.value,
        },
        csrf: true,
      });
      App.flash('已保存');
    } catch (err) { AdminCommon.apiErr(err); }
  });
})();