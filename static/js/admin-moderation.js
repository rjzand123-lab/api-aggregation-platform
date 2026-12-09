/* ============================================================
   管理后台 · 内容安全页装配（admin-moderation.js）

   ## 2026-12-08 从「系统设置」独立成页

   需求：「有一些可以从系统设置里面拿出来」。这一块包含两块性质完全不同的东西：

     ① 配置（检测范围 / 基线开关 / 违约金比例）—— 填一次就不动
     ② 违规记录表 —— 每天都在长，运营要经常翻

   设置页的设计意图是「填一次就不动」（见 admin-settings-layout.js），
   把一张每天要看的记录表塞进去，会让它既不像设置也不像日志。

   本文件只做装配与取数；两张卡片的 HTML 与保存绑定在
   admin-moderation-cards.js（那边不关心自己被放在哪个页面）。
   ============================================================ */
'use strict';

/* ------------------------------------------------------------
   页面装配：取数 → 两个标签 → 绑定保存
   ------------------------------------------------------------ */
(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  // 两张卡分别取：记录可能上千条，它读失败不该让配置卡空白
  // （那会让管理员以为功能没做）。
  const [cfgRes, recRes, rulesRes] = await Promise.allSettled([
    Api.call('/api/admin.php?route=moderation_settings', {}, true),
    Api.call('/api/admin.php?route=moderation_records', {}, true),
    Api.call('/api/admin.php?route=moderation_rules', {}, true),
  ]);
  const cfg = cfgRes.status === 'fulfilled' && cfgRes.value ? cfgRes.value : {
    level: 1, source_ids: [], tier_mask: 0, key_ids: [], auto_ban: 1, baseline: 1,
    rule_count: 0, categories: [], stats: {}, block_message: '', refund_violation_pct: 20,
  };
  const rec = recRes.status === 'fulfilled' && recRes.value ? recRes.value : { records: [], stats: {} };
  // 磁盘占用与保留期来自配置接口（moderation_settings 的 disk 字段），
  // 注入进记录卡：那张卡要显示「占了多少、留多久」，但记录接口不重复给这组数。
  rec.disk = (cfg && cfg.disk) || rec.disk || {};
  const rules = rulesRes.status === 'fulfilled' && rulesRes.value
    ? rulesRes.value : { rules: [], thresholds: {}, categories: [] };

  const tabs = AdminTabs.build([
    { id: 'cfg', label: '检测设置', html: AdminModerationCards.card(cfg) },
    {
      // 规则清单 + 自测（2026-12-08）：需求方要能看见「到底在查什么」，
      // 并且能拿真实文本验证——这是「害怕规则不完善」唯一可操作的答案。
      id: 'rules', label: '规则清单（' + (rules.rules || []).length + '）',
      html: AdminModerationRules.rulesCard(rules) + AdminModerationRules.selfTestCard(),
    },
    { id: 'rec', label: '违规记录', html: AdminModerationCards.recordsCard(rec) },
  ]);
  view.innerHTML = '<div class="view-head"><h2>内容安全</h2>'
    + '<p class="hint" style="margin:4px 0 0;">人机恋 / 破甲 / 用 AI 做违法的事：'
    + '在请求发往上游之前同步拦截，命中即落盘并封禁。</p></div>'
    + tabs.html;
  tabs.bind();
  AdminModerationCards.bind();
  AdminModerationRules.bindSelfTest();
})();