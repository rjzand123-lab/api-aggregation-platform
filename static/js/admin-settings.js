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
  // 字节格式化已随载荷卡片迁到 admin-settings-basics.js（fmtBytes），此处不再重复定义

  let d, m, n, g, rt, pl, cdn, q;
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
  // 质量保障开关同理：失败按设计默认值（全部只观察）渲染，不阻塞整页
  try { q = await Api.call('/api/admin.php?route=quality_settings', {}, true); }
  catch (e) {
    q = {
      settings: {
        context_guard_mode: '0', context_guard_warn_tokens: '200000', model_identity_guard: '0',
        protocol_validate: '0', param_guard: '0', response_integrity: '0', quality_log_fields: '1',
      },
      meta: { models_total: 0, with_window: 0, with_tools: 0, with_mode: 0 },
    };
  }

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

  // ---------- 页面骨架：5 组锚点导航 + 分组落卡 ----------
  view.innerHTML = `
    <div class="view-head"><h2>系统设置</h2></div>
    ${AdminSettingsLayout.shell([
      {
        id: 'g-access', title: '接入与模型',
        note: '决定对外模型 ID 的形态与选源方式——客户端拿到的模型名、网关怎么挑源都在这里。',
        cards: [AdminSettingsBasics.namingCard(namingRadios, namingPreview(n.mode)), AdminSettingsRouting.card(rt)],
      },
      {
        id: 'g-funding', title: '资金与激励',
        note: '新用户进门就与钱相关的两项：注册赠额、每日签到。',
        cards: [AdminSettingsBasics.marketingCard(m)],
      },
      {
        id: 'g-security', title: '安全与调试',
        note: '会话存活与排障开关；调试模式会暴露内部路径，排障完记得关。',
        cards: [AdminSettingsBasics.sessionCard(d), AdminSettingsBasics.debugCard(g)],
      },
      {
        id: 'g-diagnostic', title: '数据与诊断',
        note: '请求落盘与真实 IP 解析：影响成本、磁盘占用与按 IP 限速的准确性。',
        cards: [AdminSettingsBasics.payloadCard(pl), AdminSettingsCdn.card(cdn)],
      },
      {
        id: 'g-quality', title: '质量保障',
        note: '模型上下文、协议结构、参数与响应的分级防护，默认全部只观察不干预。',
        cards: [AdminSettingsQuality.card(q)],
      },
    ])}
  `;

  AdminSettingsLayout.mount(view);
  AdminSettingsRouting.mount(view);
  AdminSettingsCdn.mount(view);
  AdminSettingsQuality.mount(view);

  /**
   * 隐藏维护入口：在「系统设置」标题上连点 5 次。
   *
   * 为什么不做成可见开关：某些部署形态不需要对外展示「站点模式」这个
   * 概念，界面多一个开关本身就等于提示「这里有个东西可以切」。改成
   * 手势后，界面上没有任何可发现的入口。
   *
   * 只在管理端生效（本文件仅被 settings.html 加载），且需要已登录。
   * 连点窗口 1.5 秒：正常阅读/点击不会误触。
   */
  (function bindHiddenGesture() {
    const head = view.querySelector('.view-head h2');
    if (!head) return;
    let hits = 0;
    let timer = null;
    head.addEventListener('click', async () => {
      hits++;
      if (timer) clearTimeout(timer);
      timer = setTimeout(() => { hits = 0; }, 1500);
      if (hits < 5) return;
      hits = 0;
      if (timer) clearTimeout(timer);
      // 读取当前值并取反
      try {
        const cur = await Api.call('/api/admin.php?route=routing_settings');
        const nowOn = +((cur && cur.data && cur.data.self_use_mode) || 0) === 1;
        const next = nowOn ? 0 : 1;
        // 走已有的 routing_set（不另开专用路由）：前端源码里因此不需要
        // 出现任何额外路由名，少一处提示。
        await Api.call('/api/admin.php?route=routing_set', {
          method: 'POST', body: { self_use_mode: next }, csrf: true,
        });
        App.flash(next ? '已切换到精简形态（刷新后生效）' : '已恢复完整形态（刷新后生效）');
        setTimeout(() => location.reload(), 900);
      } catch (err) { AdminCommon.apiErr(err); }
    });
  })();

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
          // 赠送默认有效期（天，0 = 永久）。漏传会让该输入框「改了但没保存」。
          grant_expire_days: +(f.grant_expire_days?.value ?? 0) || 0,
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
      // 后端字段名是 naming_mode（读 body["naming_mode"]），早期前端发 mode 导致保存静默失效
      await Api.call('/api/admin.php?route=naming_set', { method: 'POST', body: { naming_mode: mode }, csrf: true });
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
