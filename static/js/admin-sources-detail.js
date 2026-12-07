/* ============================================================
   管理后台 · API源 · 反代源折叠明细（admin-sources-detail.js）

   2026-12-07 渠道合并时新增：反代渠道页并入 API源 列表后，反代特有的
   「每个账号的积分 / 签到 / 一键签到 / 模型倍率」需要有地方放。

   为什么不占主表列：这些信息只对反代源有意义，摆进主表会让普通源整片
   留白（普通源没有账号概念）。所以沿用反代渠道页原来的「主行 + 折叠明细行」
   结构，主表保持一套列，点开才看反代细节。

   为什么新建文件而不是塞进 admin-sources-row.js：那边是「一行长什么样」的
   纯函数，明细块是完全独立的职责（账号聚合展示），塞进去会超 240 死线。

   ## 为什么这里只有一个转发函数

   账号块 / 积分块 / 签到块 / 模型块全部复用 relay 页原有的
   RelayAccRender.detailBody（admin-relay-accounts-render.js）——同一份数据
   各写一套渲染，积分口径与倒计时算法迟早漂移。本文件只做两件事：
   「什么时候显示」与「模块缺失时降级」，不重写任何一块内容。

   依赖：App.esc；RelayAccRender（缺失时降级为纯文本）
   ============================================================ */
'use strict';

window.AdminSourcesDetail = (() => {
  /**
   * 明细行内容
   *
   * 渲染模块未加载时（脚本顺序错/缓存旧版本）只显示账号数量，
   * 不抛错——否则一个子模块缺失会让整张源列表渲染中断。
   */
  function body(s) {
    const list = Array.isArray(s.accounts) ? s.accounts : [];
    if (typeof RelayAccRender === 'undefined') {
      return '<div class="muted">账号 ' + list.length + ' 个（明细渲染模块未加载，请刷新页面）</div>';
    }
    // RelayAccRender.detailBody 读的字段名与后端 relaySourceItem 完全一致，
    // 合并后仍是同一份投影，直接复用。
    return RelayAccRender.detailBody(s);
  }

  /**
   * 顶部汇总条（2026-12-07 恢复）
   *
   * 需求原话：「之前在返代渠道页面的那几个对渠道相关的功能」。
   * 原来反代渠道页顶部有一条：渠道 N/M · 账号 N · 自动签到 N · 合计剩余积分 N，
   * 外加「积分已用完」的红色徽标。合并时漏掉了，这里按同一口径恢复。
   *
   * 统计只算**当前档位 TAB 下已显示的**反代源，不是全站反代源——
   * 管理员切到「最高」档时看的是这一档的家底，混进别的档会让他对不上数。
   */
  function summary(list) {
    const items = (list || []).filter(s => s && s.is_relay);
    if (!items.length) return '';
    const total = items.length;
    const enabled = items.filter(i => +i.status).length;
    const accounts = items.reduce((n, i) => n + (Array.isArray(i.accounts) ? i.accounts.length : (i.key_count || 0)), 0);
    const checkin = items.reduce((n, i) => n + (Array.isArray(i.accounts)
      ? i.accounts.filter(a => a.checkin && a.checkin.enabled).length : 0), 0);
    const credits = items.reduce((sum, i) => sum + (Number(i.credits_sum) || 0), 0);
    const exhausted = items.reduce((n, i) => n + (Number(i.accounts_exhausted) || 0), 0);
    // 金额口径与原反代页一致：两位小数
    const num = v => String(Math.round(Number(v) * 100) / 100);
    const chip = (label, value, cls) => '<span class="badge ' + cls
      + '" style="font-weight:600;padding:5px 10px;">' + label + ' ' + value + '</span>';
    return '<div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;margin:0 0 10px;">'
      + '<span class="muted" style="font-size:12px;">本档反代渠道</span>'
      + chip('渠道', enabled + ' / ' + total, 'mid')
      + chip('账号', accounts, 'off')
      + chip('自动签到', checkin, checkin ? 'on' : 'off')
      + chip('合计剩余积分', num(credits), 'ok')
      + (exhausted ? chip('积分已用完', exhausted, 'err') : '')
      + '</div>';
  }

  return { body: body, summary: summary };
})();
