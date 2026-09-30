/* ============================================================
   管理后台 · 系统设置（admin/settings.html）
   会话安全：管理端/个人中心各自独立的空闲超时（分钟，0=不限制）
   营销激励：注册赠额 + 每日签到（配置存 settings 表）
   模型命名模式：全局决定 /v1/models 模型 ID 的前缀样式（settings.naming_mode）
   写入口仅限管理员会话 + CSRF
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;

  let d, m, n;
  try { d = await Api.call('/api/admin.php?route=session_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  try { m = await Api.call('/api/admin.php?route=marketing_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  try { n = await Api.call('/api/admin.php?route=naming_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }

  const namingRadios = Object.keys(n.modes || {}).map(k => {
    const opt = n.modes[k];
    return `<label style="display:flex;gap:10px;align-items:flex-start;padding:9px 12px;border:1px solid #3a4456;border-radius:10px;cursor:pointer;">
      <input type="radio" name="naming_mode" value="${k}" ${n.mode === k ? 'checked' : ''} style="margin-top:3px;">
      <span>
        <b>${T(opt.label)}</b>
        <span style="display:block;font-size:12px;color:var(--ink-dim);margin-top:3px;">${T(opt.note)}</span>
      </span>
    </label>`;
  }).join('');

  const namingPreview = modeKey => {
    const exs = (n.examples || []).map(e => `<code class="mono" style="padding:3px 8px;border-radius:6px;background:#0d1220;">${T(e.ids[modeKey] || '')}</code>`).join(' ');
    return exs || '<span style="color:var(--ink-dim);">（当前没有启用源的模型可作示例）</span>';
  };

  view.innerHTML = `
    <div class="view-head"><h2>系统设置</h2></div>
    <div class="grid-2">
    <div class="card" style="padding:18px 20px;">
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

    <div class="card" style="padding:18px 20px;">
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
    </div>

    <div class="card span-2" style="padding:18px 20px;">
      <b>模型命名模式</b>
      <p style="margin:8px 0 14px;font-size:12.5px;color:var(--ink-dim);line-height:1.7;">
        决定 <code>/v1/models</code> 里所有模型 ID 的前缀样式，切换后<b>全局立即生效</b>（settings 无缓存）。
        旧客户端兼容期内照常可用：<code>free/mid/high/paid</code> 始终能被解析，不必连夜改配置；
        新客户端请按下方所选模式的示例调用。模型名变更不影响费率/标签（库中存的是不含前缀的裸名）。
      </p>
      <div id="naming-radios" style="display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:8px;">${namingRadios}</div>
      <div style="margin:14px 0 4px;font-size:12.5px;color:var(--ink-dim);">当前模式示例（取自启用源真实模型）：</div>
      <div id="naming-preview" style="display:flex;gap:8px;flex-wrap:wrap;">${namingPreview(n.mode)}</div>
      <button class="btn primary" id="naming-save" style="margin-top:14px;">保存命名模式</button>
    </div>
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

  const updateModeUI = () => {
    const cur = view.querySelector('input[name="naming_mode"]:checked');
    if (cur) view.querySelector('#naming-preview').innerHTML = namingPreview(cur.value);
  };
  view.querySelectorAll('#naming-radios input[name="naming_mode"]').forEach(r => r.addEventListener('change', updateModeUI));

  document.getElementById('naming-save').addEventListener('click', async () => {
    const mode = view.querySelector('input[name="naming_mode"]:checked').value;
    try {
      await Api.call('/api/admin.php?route=naming_set', { method: 'POST', body: { mode }, csrf: true });
      App.flash('命名模式已保存：' + mode + '（/v1/models 已切换）');
    } catch (err) { AdminCommon.apiErr(err); }
  });
})();
