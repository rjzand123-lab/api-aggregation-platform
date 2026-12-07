/* ============================================================
   管理后台 · 系统设置（admin/settings.html）
   会话安全：管理端/个人中心各自独立的空闲超时（分钟，0=不限制）
   营销激励：注册赠额 + 每日签到（配置存 settings 表）
   模型命名模式：全局决定 /v1/models 模型 ID 的前缀样式（settings.naming_mode）
   路由与模型 ID：两个运行时开关（卡片逻辑见 admin-settings-routing.js）
   请求载荷记录：settings.payload_log（默认关；开启才落盘请求体/上游错误体）
   CDN 真实 IP：卡片逻辑见 admin-settings-cdn.js（模式/可信网段/透传头/当前识别 IP）
   写入口仅限管理员会话 + CSRF

   2026-11-25 拆分（原文件 219 行 > 200 行硬上限）：
     · 命名单选/预览 + 各表单与开关绑定 → admin-settings-forms.js
     · 本文件 → 取数、页面骨架装配、隐藏维护手势
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  // 字节格式化已随载荷卡片迁到 admin-settings-basics.js（fmtBytes），此处不再重复定义

  let d, m, n, g, rt, pl, cdn, q, rpm;
  try { d = await Api.call('/api/admin.php?route=session_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  try { m = await Api.call('/api/admin.php?route=marketing_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  try { n = await Api.call('/api/admin.php?route=naming_settings', {}, true); } catch (e) { return AdminCommon.apiErr(e); }
  // 调试开关读取失败不应阻塞整页设置
  try { g = await Api.call('/api/admin.php?route=debug_status', {}, true); }
  catch (e) { g = { enabled: 0, config_default: 0, flag_file: 0, log_bytes: 0 }; }
  // 路由开关同理：失败按契约默认值（索引关 / 对外裸名开）渲染，不阻塞整页。
  // 2026-11-27 补齐「容错与冷却」卡要读的字段（故障转移/冷却/编程参考分阈值），
  // 否则读取失败时那张卡会渲染成 0 或空，管理员会以为线上值被清空了。
  try { rt = await Api.call('/api/admin.php?route=routing_settings', {}, true); }
  catch (e) {
    rt = {
      use_abilities: 0, expose_bare: 1,
      failover_max_sources: 3, route_cooldown_enabled: 1,
      key_cooldown_sec: 60, quota_cooldown_sec: 3600, credit_cooldown_sec: 3600,
      coding_ref_threshold: 50,
    };
  }
  // 载荷记录开关同理：失败按「关闭」渲染
  try { pl = await Api.call('/api/admin.php?route=payload_settings', {}, true); }
  catch (e) { pl = { enabled: 0, files: 0, bytes: 0 }; }
  // CDN 真实 IP 同理：失败按「关闭」契约默认值渲染，不阻塞整页
  try { cdn = await Api.call('/api/admin.php?route=cdn_settings', {}, true); }
  catch (e) { cdn = { cdn_mode: 'off', cdn_trusted_cidrs: '', cdn_ip_header: 'x-forwarded-for', cdn_trust_all: 0, detected_ip: '' }; }
  // 每分钟限速等级默认值：失败按后端兜底值渲染（初级10/中级20/高级40/最高不限）
  try { rpm = await Api.call('/api/admin.php?route=rpm_settings', {}, true); }
  catch (e) {
    rpm = { rpm_level_0: 10, rpm_level_1: 20, rpm_level_2: 40, rpm_level_3: -1,
            level_names: ['初级', '中级', '高级', '最高'] };
  }
  // 日志保留期同理：失败按后端默认值（7 天 / 15 天）渲染，不阻塞整页
  let lr;
  try { lr = await Api.call('/api/admin.php?route=log_retention_settings', {}, true); }
  catch (e) { lr = { log_retain_days: 7, balance_log_retain_days: 15, default_log_days: 7, default_balance_days: 15, min_days: 1, max_days: 3650 }; }
  // 在线支付配置：失败按「未配置」渲染（密钥永不下发，只有布尔标记）
  let pay;
  try { pay = await Api.call('/api/admin.php?route=pay_settings', {}, true); }
  catch (e) { pay = { pay_biz_line: '', pay_api_key_set: false, pay_notify_base: '', ready: false }; }
  // 节假日半价同理：失败按默认（仅 DeepSeek）渲染，不阻塞整页
  let hd;
  try { hd = await Api.call('/api/admin.php?route=holiday_settings', {}, true); }
  catch (e) {
    hd = {
      mode: 'deepseek',
      options: [
        { v: 'deepseek', label: '仅 DeepSeek 模型（默认）' },
        { v: 'all', label: '全站所有模型' },
        { v: 'off', label: '关闭' },
      ],
      holidays: '',
      note: '仅国庆与春节生效',
    };
  }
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

  // 额度包用尽口径：失败按「默认口径 + 计数未知」渲染，不阻塞整页。
  // 计数读不到时显示 0 而不是报错——它只是决策参考，不该让整页设置打不开。
  let exh;
  try { exh = await Api.call('/api/admin.php?route=part_exhaust_settings', {}, true); }
  catch (e) { exh = { policy: 0, name: '任一项满即用尽（安全优先）', count: 0, pending: 0, since: '', options: [] }; }

  // 复读熔断参数同理：失败按「无可调参数」渲染，不阻塞整页
  let rep;
  try { rep = await Api.call('/api/admin.php?route=repetition_settings', {}, true); }
  catch (e) { rep = { items: [], effective: {} }; }

  const namingRadios = AdminSettingsForms.namingRadios(n);
  const namingPreview = modeKey => AdminSettingsForms.namingPreview(n, modeKey);

  // ---------- 页面骨架：6 组按钮宫格 + 分组落卡 ----------
  view.innerHTML = `
    <div class="view-head"><h2>系统设置</h2></div>
    ${AdminSettingsLayout.shell([
      {
        id: 'g-access', title: '接入与模型',
        note: '决定对外模型 ID 的形态与选源方式——客户端拿到的模型名、网关怎么挑源都在这里。',
        cards: [AdminSettingsBasics.namingCard(namingRadios, namingPreview(n.mode)), AdminSettingsRouting.card(rt)],
      },
      {
        id: 'g-fault', title: '容错与冷却',
        note: '上游失败时的行为：换几个源、失败后冷却多久、复读怎么截断。',
        cards: [AdminSettingsRoutingAdvanced.card(rt), AdminSettingsRepetition.card(rep)],
      },
      {
        id: 'g-funding', title: '资金与激励',
        note: '新用户进门就与钱相关的两项：注册赠额、每日签到。',
        cards: [AdminSettingsBasics.marketingCard(m), AdminSettingsHoliday.card(hd)],
      },
      {
        id: 'g-security', title: '安全与调试',
        note: '会话存活、改密与排障开关；调试模式会暴露内部路径，排障完记得关。',
        cards: [AdminSettingsBasics.sessionCard(d), AdminSettingsAccount.card(), AdminSettingsBasics.debugCard(g)],
      },
      {
        id: 'g-diagnostic', title: '数据与诊断',
        note: '请求落盘与真实 IP 解析：影响成本、磁盘占用与按 IP 限速的准确性。',
        cards: [AdminSettingsBasics.payloadCard(pl), AdminSettingsLogRetention.card(lr), AdminSettingsCdn.card(cdn)],
      },
      {
        id: 'g-pay', title: '在线支付',
        note: '聚合支付平台接入：商户号与签名密钥填齐后用户端才能下单充值。',
        cards: [AdminSettingsPay.card(pay)],
      },
      {
        id: 'g-rpm', title: '限速',
        note: '每分钟请求上限：保护本站不被刷爆。账号与 IP 双重锁定，多开账号绕不过。',
        cards: [AdminSettingsRpm.card(rpm)],
      },
      {
        id: 'g-quality', title: '质量保障',
        note: '模型上下文、协议结构、参数与响应的分级防护，默认全部只观察不干预。',
        cards: [AdminSettingsQuality.card(q)],
      },
      {
        id: 'g-grant', title: '额度包口径',
        note: '分项额度包「算不算用尽」的判定口径。这是产品规则，切换前先看计数。',
        cards: [AdminSettingsExhaust.card(exh)],
      },
    ])}
  `;

  AdminSettingsLayout.mount(view);
  AdminSettingsRouting.mount(view);
  AdminSettingsRoutingAdvanced.mount(view);
  AdminSettingsRepetition.mount(view);
  AdminSettingsCdn.mount(view);
  AdminSettingsRpm.mount(view);
  AdminSettingsPay.mount(view);
  AdminSettingsLogRetention.mount(view);
  AdminSettingsQuality.mount(view);
  AdminSettingsExhaust.mount(view);
  AdminSettingsHoliday.mount(view);
  AdminSettingsAccount.mount(view);
  // 命名模式/会话/营销/调试/载荷的表单与开关绑定
  AdminSettingsForms.bind(view, n);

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
})();
