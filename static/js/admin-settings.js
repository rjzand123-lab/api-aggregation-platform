/* ============================================================
   管理后台 · 系统设置（admin/settings.html）
   会话安全：管理端/个人中心各自独立的空闲超时（分钟，0=不限制）
   营销激励：注册赠额 + 每日签到（配置存 settings 表）
   模型命名模式：全局决定 /v1/models 模型 ID 的前缀样式（settings.naming_mode）
   路由与模型 ID：两个运行时开关（卡片逻辑见 admin-settings-routing.js）
   请求载荷记录：settings.payload_log（默认关；开启才落盘请求体/上游错误体）
   CDN 真实 IP：卡片逻辑见 admin-settings-cdn-20261115.js（模式/可信网段/透传头/当前识别 IP）
   写入口仅限管理员会话 + CSRF
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  /** 字节数 → 可读体积（与日志页口径一致） */
  const fmtBytes = n => {
    n = +n || 0;
    if (n >= 1073741824) return (n / 1073741824).toFixed(2) + ' GB';
    if (n >= 1048576) return (n / 1048576).toFixed(2) + ' MB';
    if (n >= 1024) return (n / 1024).toFixed(1) + ' KB';
    return n + ' B';
  };

  let d, m, n, g, rt, pl, cdn;
  try { d = await Api.call('/api/admin.php?route=session_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  try { m = await Api.call('/api/admin.php?route=marketing_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  try { n = await Api.call('/api/admin.php?route=naming_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  // 调试开关读取失败不应阻塞整页设置
  try { g = await Api.call('/api/admin.php?route=debug_status', {}, true); }
  catch (e) { g = { enabled: 0, config_default: 0, flag_file: 0, log_bytes: 0 }; }
  // 路由开关同理：失败按契约默认值（索引关 / 对外裸名开）渲染，不阻塞整页
  try { rt = await Api.call('/api/admin.php?route=routing_settings', {}, true); }
  catch (e) { rt = { use_abilities: 0, expose_bare: 1 }; }
  // 载荷记录开关同理：失败按「关闭」渲染
  try { pl = await Api.call('/api/admin.php?route=payload_settings', {}, true); }
  catch (e) { pl = { enabled: 0, files: 0, bytes: 0 }; }
  // CDN 真实 IP 同理：失败按「关闭」契约默认值渲染，不阻塞整页
  try { cdn = await Api.call('/api/admin.php?route=cdn_settings', {}, true); }
  catch (e) { cdn = { cdn_mode: 'off', cdn_trusted_cidrs: '', cdn_ip_header: 'x-forwarded-for', cdn_trust_all: 0, detected_ip: '' }; }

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

    <div class="card" style="padding:18px 20px;">
      <b>调试模式</b>
      <p style="margin:8px 0 14px;font-size:12.5px;color:var(--ink-dim);line-height:1.7;">
        打开后，页面右下角会出现错误浮层，逐条列出<b>级别 / 文件:行号 / 消息 / 堆栈</b>，
        API 请求写入 <code>runtime/debug.log</code>。关闭后错误只进 PHP 日志，用户看不到任何细节。
        <b>排障完务必关掉</b>：开着会把内部路径暴露给自己（仅管理员可见，普通用户无此页面）。
      </p>
      <div style="display:flex;align-items:center;gap:14px;flex-wrap:wrap;">
        <label class="sw">
          <input type="checkbox" id="debug-switch" ${+g.enabled ? 'checked' : ''}>
          <span class="sw-track"><span class="sw-knob"></span></span>
          <span class="sw-label">当前：${+g.enabled ? '已开启' : '已关闭'}</span>
        </label>
        <button class="btn" id="debug-clear" type="button">清空 debug.log</button>
        <span class="sw-note">日志 ${(+g.log_bytes / 1024).toFixed(1)} KB · 配置文件默认：${+g.config_default ? '开' : '关'}</span>
      </div>
    </div>

    <div class="card" style="padding:18px 20px;">
      <b>请求载荷记录</b>
      <p style="margin:8px 0 14px;font-size:12.5px;color:var(--ink-dim);line-height:1.7;">
        开启后，每次 /v1 请求的<b>完整请求体</b>与上游错误体会压缩落到
        <code>runtime/logs/payload/</code>，请求日志页每行出现「查看请求」，可回看那次对话上游实际收到的参数。
        <b>默认关闭</b>：单条载荷常有 MB 级（一个长对话约 1.4MB），记录属于纯排障开销。
        关闭后不再记录新载荷，<b>历史已落盘的文件不受影响</b>；需要清理可在请求日志页用「清理日志」按保留期一并删除。
        <br>开启时保证<b>不截断</b>：正文完整落盘（文件无大小上限），落盘失败降级写库时超长内容自动分段存储，绝不切掉 JSON 尾部参数。
      </p>
      <div style="display:flex;align-items:center;gap:14px;flex-wrap:wrap;">
        <label class="sw">
          <input type="checkbox" id="payload-switch" ${+pl.enabled ? 'checked' : ''}>
          <span class="sw-track"><span class="sw-knob"></span></span>
          <span class="sw-label">当前：${+pl.enabled ? '已开启' : '已关闭'}</span>
        </label>
        <span class="sw-note">已落盘 ${+pl.files || 0} 个文件 · 占用 ${fmtBytes(pl.bytes)}</span>
      </div>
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

    ${AdminSettingsRouting.card(rt)}

    ${AdminSettingsCdn.card(cdn)}
    </div>`;

  AdminSettingsRouting.mount(view);
  AdminSettingsCdn.mount(view);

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

  // ---------- 调试模式 ----------
  const debugSwitch = document.getElementById('debug-switch');
  const debugLabel = debugSwitch.closest('.sw').querySelector('.sw-label');
  debugSwitch.addEventListener('change', async () => {
    const on = debugSwitch.checked ? 1 : 0;
    try {
      await Api.call('/api/admin.php?route=debug_set', { method: 'POST', body: { enabled: on }, csrf: true });
      debugLabel.textContent = '当前：' + (on ? '已开启' : '已关闭');
      App.flash(on ? '调试已开启，刷新页面即可看到错误浮层' : '调试已关闭');
    } catch (err) {
      debugSwitch.checked = !debugSwitch.checked;   // 失败回滚开关状态
      AdminCommon.apiErr(err);
    }
  });

  document.getElementById('debug-clear').addEventListener('click', async () => {
    try {
      await Api.call('/api/admin.php?route=debug_clear_log', { method: 'POST', body: {}, csrf: true });
      App.flash('debug.log 已清空');
    } catch (err) { AdminCommon.apiErr(err); }
  });

  // ---------- 请求载荷记录开关 ----------
  const payloadSwitch = document.getElementById('payload-switch');
  const payloadLabel = payloadSwitch.closest('.sw').querySelector('.sw-label');
  payloadSwitch.addEventListener('change', async () => {
    const on = payloadSwitch.checked ? 1 : 0;
    try {
      await Api.call('/api/admin.php?route=payload_set', { method: 'POST', body: { enabled: on }, csrf: true });
      payloadLabel.textContent = '当前：' + (on ? '已开启' : '已关闭');
      App.flash(on ? '已开启请求载荷记录：新请求可回看请求体' : '已关闭请求载荷记录：新请求不再保存请求体');
    } catch (err) {
      payloadSwitch.checked = !payloadSwitch.checked;   // 失败回滚开关状态
      AdminCommon.apiErr(err);
    }
  });
})();
