/* ============================================================
   管理后台 · 系统设置（admin/settings.html）
   会话安全：管理端/个人中心各自独立的空闲超时（分钟，0=不限制）
   营销激励：注册赠额 + 每日签到（配置存 settings 表）
   模型命名模式：全局决定 /v1/models 模型 ID 的前缀样式（settings.naming_mode）
   路由与模型 ID：两个运行时开关（卡片逻辑见 admin-settings-routing.js）
   请求载荷记录：settings.payload_log（默认关；开启才落盘请求体/上游错误体）
   CDN 真实 IP：卡片逻辑见 admin-settings-cdn.js（模式/可信网段/透传头/当前识别 IP）
   写入口仅限管理员会话 + CSRF

   2026-11-25 拆分：命名单选/预览 + 各表单与开关绑定 → admin-settings-forms.js，
   本文件 → 取数、页面骨架装配、隐藏维护手势。
   2026-12-07 再拆：取数兜底值 → admin-settings-fetch.js。
   2026-12-25 页内标签：原宫格设置放「系统设置」标签，调度与会话并入「调度与会话」标签。
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');

  // 取数 + 每项的契约兜底值在 admin-settings-fetch.js；主数据读不到时那边
  // 已提示并返回 null，这里直接中止。
  const fetched = await AdminSettingsFetch.load();
  if (!fetched) return;
  const { d, m, n, g, rt, pl, pu, cdn, q, rpm, hd, rep, u, ua, us } = fetched;

  const namingRadios = AdminSettingsForms.namingRadios(n);
  const namingPreview = modeKey => AdminSettingsForms.namingPreview(n, modeKey);

  // ---------- 「系统设置」标签内容：宫格按钮 + 分组落卡 ----------
  const settingsHtml = `
    <div class="view-head"><h2>系统设置</h2></div>
    ${AdminSettingsLayout.shell([
      {
        id: 'g-access', title: '接入与模型',
        note: '决定对外模型 ID 的形态、选源方式与按渠道的客户端身份句改写——客户端拿到的模型名、网关怎么挑源、用户自建渠道是否进入调度都在这里。',
        cards: [AdminSettingsBasics.namingCard(namingRadios, namingPreview(n.mode)), AdminSettingsRouting.card(rt), AdminSettingsBasics.userSourceCard(us), AdminSettingsBasics.promptUnflagCard(pu)],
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
        // 界面显示放在安全与调试之前：它决定的是「整站看起来多大」。
        id: 'g-ui', title: '界面显示',
        note: '全站字号档位：4 级字号统一缩放，改完立即生效。',
        cards: [AdminSettingsUI.card(u)],
      },
      {
        id: 'g-security', title: '安全与调试',
        note: '会话存活、改密与排障开关；调试模式会暴露内部路径，排障完记得关。',
        cards: [AdminSettingsBasics.sessionCard(d), AdminSettingsAccount.card(), AdminSettingsBasics.debugCard(g)],
      },
      {
        // 2026-12-08 搬走两项：「日志保留期」去日志页，「在线支付」去订单页。
        id: 'g-diagnostic', title: '数据与诊断',
        note: '请求落盘与真实 IP 解析：影响成本、磁盘占用与按 IP 限速的准确性。',
        cards: [AdminSettingsBasics.payloadCard(pl), AdminSettingsCdn.card(cdn)],
      },
      {
        id: 'g-rpm', title: '限速',
        note: '每分钟请求上限：保护本站不被刷爆。账号与 IP 双重锁定，多开账号绕不过。',
        cards: [AdminSettingsRpm.card(rpm)],
      },
      {
        id: 'g-userauth', title: '用户系统',
        note: '登录/注册/找回密码接口由本站实现还是转发到认证平台；发信配置与应用 API 密钥。',
        cards: [AdminSettingsUserAuth.card(ua)],
      },
      {
        id: 'g-quality', title: '质量保障',
        note: '模型上下文、协议结构、参数与响应的分级防护，默认全部只观察不干预。',
        cards: [AdminSettingsQuality.card(q)],
      },
      // 2026-12-08 搬走两项：「额度包口径」→ 商品页，「内容安全检测」→ 独立页。
    ])}
  `;

  // ---------- 页内标签：系统设置 / 调度与会话 ----------
  const dispatchHtml = window.AdminDispatch
    ? window.AdminDispatch.html()
    : '<div class="alert err">调度会话资源未加载，请强制刷新（Ctrl+Shift+R）后重试</div>';
  const tabs = AdminTabs.build([
    { id: 'settings', label: '系统设置', html: '<div id="settings-host">' + settingsHtml + '</div>' },
    { id: 'dispatch', label: '调度与会话', html: dispatchHtml },
  ]);
  view.innerHTML = tabs.html;
  tabs.bind(view);

  AdminSettingsLayout.mount(view);
  AdminSettingsRouting.mount(view);
  AdminSettingsRoutingAdvanced.mount(view);
  AdminSettingsRepetition.mount(view);
  AdminSettingsCdn.mount(view);
  AdminSettingsRpm.mount(view);
  AdminSettingsQuality.mount(view);
  AdminSettingsHoliday.mount(view);
  AdminSettingsAccount.mount(view);
  AdminSettingsUserAuth.mount(view);
  // 命名模式/会话/营销/调试/载荷的表单与开关绑定
  AdminSettingsForms.bind(view, n);
  // 界面字号/行距卡片的保存（四组一次提交）
  AdminSettingsUI.bind();
  // 调度与会话标签：各区块挂载（面板常驻 DOM，mount 时绑定）
  if (window.AdminDispatch) window.AdminDispatch.mount(view);

  /**
   * 隐藏维护入口：在「系统设置」标题上连点 5 次。
   * 只在管理端生效，需已登录；连点窗口 1.5 秒。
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
      try {
        const cur = await Api.call('/api/admin?route=routing_settings');
        const nowOn = +((cur && cur.data && cur.data.self_use_mode) || 0) === 1;
        const next = nowOn ? 0 : 1;
        await Api.call('/api/admin?route=routing_set', {
          method: 'POST', body: { self_use_mode: next }, csrf: true,
        });
        App.flash(next ? '已切换到精简形态（刷新后生效）' : '已恢复完整形态（刷新后生效）');
        setTimeout(() => location.reload(), 900);
      } catch (err) { AdminCommon.apiErr(err); }
    });
  })();
})();
