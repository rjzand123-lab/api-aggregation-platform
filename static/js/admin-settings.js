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
   2026-12-07 再拆（208 行）：取数与每项的契约兜底值 → admin-settings-fetch.js
     （那部分是与后端一一对应的默认值对象，占了大半篇幅）；
     本文件只剩骨架装配与隐藏维护手势。
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  // 字节格式化已随载荷卡片迁到 admin-settings-basics.js（fmtBytes），此处不再重复定义

  // 取数 + 每项的契约兜底值在 admin-settings-fetch.js；主数据读不到时那边
  // 已提示并返回 null，这里直接中止（与拆分前的 return 行为一致）。
  const fetched = await AdminSettingsFetch.load();
  if (!fetched) return;
  const { d, m, n, g, rt, pl, cdn, q, rpm, lr, pay, hd, exh, rep, u, md, mdRec } = fetched;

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
        // 界面显示放在安全与调试之前：它决定的是「整站看起来多大」，
        // 与排障/会话这类安全项不是同一类，也不该被排到最后。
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
      {
        // 内容安全检测放在最后：它是合规闸门，不属于日常调参，
        // 摆太靠前会让人误以为要天天动它。
        id: 'g-moderation', title: '内容安全检测',
        note: '人机恋 / 破甲 / 用 AI 做违法的事：发上游之前同步拦截，命中落盘并封禁。',
        cards: [AdminSettingsModeration.card(md), AdminSettingsModeration.recordsCard(mdRec)],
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
  // 内容安全检测：保存按钮（卡片本身无状态，绑定在这里统一做）
  AdminSettingsModeration.bind();
  // 命名模式/会话/营销/调试/载荷的表单与开关绑定
  AdminSettingsForms.bind(view, n);
  // 界面字号/行距卡片的保存（四组一次提交）已随卡片拆到 admin-settings-ui.js
  AdminSettingsUI.bind();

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
