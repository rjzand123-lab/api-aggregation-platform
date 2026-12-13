/* ============================================================
   用户端 · 购买商品（user-shop.js）

   职责：拉商品 → 按档位分组 → 渲染卡片 → 点购买弹支付。
   不负责支付本身（在 user-wallet-shop-pay.js，复用）。

   ## 5 个 TAB（2026-12-04）

   需求原话：「商城中心里面也做 TAB 标签，一种是免费，一种是因为我们有
   额度包跟那个直接进行的充值，那么额度包那边就分为初级、中级、高级、
   最高这四种不同的额度包，包括还有余额单独一个 tab 标签，也就是需要 5 个 TAB」。

   所以：

     初级 / 中级 / 高级 / 最高 / 余额

   ## 2026-12-07：去掉「免费」字样

   需求原话：「把用户购买商品的页面的初级那个免费可用那几个字给它移除掉」。
   初级 TAB 原本带一个「免费可用」徽标，与管理员后台的「初级（免费）」
   标签文案一并去掉——档位就叫初级，免费额度是产品策略，不该写在标签上。

   ## 描述文案一律来自后台

   商品名、价格、额度、剩余份数、描述 —— 全部由管理员在后台填写，
   前端不硬编码任何渠道名或话术（渠道会变，写死等于每次换渠道都要发版）。
   ============================================================ */
(function () {
  'use strict';

  // ## 卡片渲染已拆到 user-shop-card.js（2026-12-08）
  //
  // 本文件原来同时管「TAB 定义与分组」和「一张卡长什么样」。加完卡片
  // 的信息区（单价 / 省多少 / 用完怎么办）后 240 行顶到死线，故拆开。
  // 拆的依据是职责：本文件是页面骨架，那个是纯格式化。
  const C = window.UserShopCard;
  if (!C) return; // 加载顺序错（见 shop.html 注释）时整块不注册，不抛错连坐页面
  const money = C.money;

  /**
   * 转义：商品名/描述来自后台，必须转义（防后台被注入时影响用户端）。
   * 用 common.js 的 App.esc（2026-12-07 重复代码自查：此处原有一份手写的
   * 同义实现，转义表与 App.esc 完全一致）。
   */
  const esc = App.esc;

  // 额度数字的格式化与分项展示在 user-shop-quota.js（2026-12-06）。
  // 说明卡的对照表也要用同一套数字格式，放在本文件里会让 note 反向依赖 shop。
  const Q = window.ShopQuota;
  if (!Q) return; // 加载顺序错（见 shop.html 注释）时整块不注册，不抛错连坐页面
  const quotaText = Q.quotaText;

  /**
   * TAB 定义：5 个标签，与需求方口径逐字对应
   *
   * tier 是**档位掩码**（后端 products.tier_mask）：
   *   1=初级 2=中级 4=高级 8=最高 0=余额充值
   *
   * 为什么用掩码而不是「序号」：商品表里存的就是掩码，多一次映射
   * 就多一处可能对不上的地方。
   */
  const TABS = [
    { key: 'tier1', mask: 1, name: '初级', badge: '',
      // 每天 1000 万是**初级档**的免费额度，不能调高级模型（按档位扣减，
      // 高级档根本扣不到日额度）。不写清用户会以为能拿去跑高级模型。
      hint: '基础模型通道。每天赠送 1000 万 token 免费额度，只够调初级档模型；用完即止，明天 0 点重置。' },
    { key: 'tier2', mask: 2, name: '中级', badge: '',
      hint: '响应更稳、并发更宽松，适合每天都要用一阵的重度日常。' },
    { key: 'tier3', mask: 4, name: '高级', badge: '',
      hint: '接入高能力模型，长上下文与复杂推理不掉链子。' },
    { key: 'tier4', mask: 8, name: '最高', badge: '',
      hint: '全量渠道与顶配模型，关键任务、长链路 Agent 用它。' },
    { key: 'topup', mask: 0, name: '余额', badge: '',
      // 余额是预付款（《实施条例》第二十二条要求约定退还方式），所以这里写明
      // 退还未消费部分；它不涉及额度折算，故不挂购买前的退款确认弹窗。
      hint: '按实际调用量扣费，余额不过期，可用于任何一档模型；未消费余额可原路退回。' },
  ];

  /** 商品 → 所属 TAB（按 kind 与 tier_mask） */
  function tabOf(p) {
    if (p.kind === 'topup') return 'topup';
    const m = +p.tier_mask || 0;
    for (let i = 0; i < TABS.length; i++) {
      if (TABS[i].mask === m) return TABS[i].key;
    }
    // 未知档位落到初级：宁可让它在最低档出现，也不要「商品消失了」
    return 'tier1';
  }

  /** 按 TAB 分组 */
  function groupByTab(items) {
    const out = {};
    TABS.forEach(t => { out[t.key] = []; });
    items.forEach(p => { (out[tabOf(p)] || out.tier1).push(p); });
    return out;
  }

  /** 卡片渲染委托给 user-shop-card.js（纯格式化模块） */
  const cardHTML = C.cardHTML;

  /**
   * 同价分组（2026-12-13）：同一 TAB 内价格相同的额度包合成一组。同一价格
   * 原本每版一张卡，用户得先看出「这几张是同一个东西」才能比较。只合并
   * quota 商品；组内按版本固定序，不依赖数据库返回顺序。
   */
  function groupByPrice(items) {
    const map = new Map();
    const out = [];
    (items || []).forEach(function (p) {
      // 余额/其他非额度包不分组：每个商品各自一张卡
      if (p.kind !== 'quota') {
        out.push({ priceFen: +p.price_fen || 0, items: [p], topup: true });
        return;
      }
      const key = +p.price_fen || 0;
      let g = map.get(key);
      if (!g) {
        g = { priceFen: key, items: [], topup: false };
        map.set(key, g);
        out.push(g);
      }
      g.items.push(p);
    });
    out.forEach(function (g) {
      g.items.sort(function (a, b) { return Q.versionOrder(a) - Q.versionOrder(b); });
    });
    // 价格升序：用户决策路径是「我预算多少」；余额组按 price_fen 同样适用
    out.sort(function (a, b) { return a.priceFen - b.priceFen; });
    return out;
  }

  /**
   * 一组默认选中哪个版本：高峰版（组内 token 最少、全时段可用、不需额外
   * 解释，理解成本最低）。它售罄时顺延到下一个未售罄的；全组售罄选第一版。
   */
  function defaultOf(group) {
    const items = group.items || [];
    if (!items.length) return null;
    const avail = items.filter(function (p) { return (+p.stock || 0) > 0; });
    if (!avail.length) return items[0];
    // items 已按版本序排好，第一个可用就是「最靠前的可用版本」
    return avail[0];
  }

  /** 一组的卡片 HTML：单商品组走原来的单卡，多商品组走分组卡 */
  function groupHTML(group) {
    if (!group) return '';
    const items = group.items || [];
    if (items.length <= 1) return cardHTML(items[0]);
    return C.groupCardHTML(items, defaultOf(group));
  }

  /** 标记「推荐」档：同一价格组内额度最大、且未售罄的那个（详见下方注释）。 */
  function markFeatured(items) {
    const groups = groupByTab(items);
    TABS.forEach(t => {
      if (t.key === 'topup') return; // 余额不标推荐
      // 2026-12-13 分组后重新定义到组内：推荐是「同价三版里额度最大、且未售罄」
      // 的那一版，表现为该卡标推荐、该版本按钮带「推荐」小字。不再跨价位取
      // 「全 TAB 额度最大」——分组后每张卡是独立选择，跨价位挑一个只会让最贵
      // 的那张永远带角标，反而没有指导意义。
      groupByPrice(groups[t.key] || []).forEach(g => {
        const cands = (g.items || []).filter(p => (+p.stock || 0) > 0);
        if (!cands.length) return;
        cands.sort((a, b) => {
          const d = (+b.token_limit || 0) - (+a.token_limit || 0);
          return d !== 0 ? d : Q.versionOrder(a) - Q.versionOrder(b);
        });
        cands[0].__featured = true;
      });
    });
  }

  /**
   * TAB 条：每个标签带该档在售数量，用户一眼看到哪档有货
   *
   * @param {object} groups  groupByTab 的结果
   * @param {string} curTab  当前选中的 key
   */
  function tabsHTML(groups, curTab) {
    return '<div class="shop-tabs" role="tablist">'
      + TABS.map(t => {
        const n = (groups[t.key] || []).length;
        const on = t.key === curTab;
        return '<button type="button" class="shop-tab' + (on ? ' is-on' : '') + '"'
          + ' role="tab" aria-selected="' + on + '" data-tab="' + t.key + '">'
          + '<span class="shop-tab-name">' + esc(t.name) + '</span>'
          + (t.badge ? '<span class="shop-tab-badge">' + esc(t.badge) + '</span>' : '')
          + (n ? '<span class="shop-tab-n">' + n + '</span>' : '')
          + '</button>';
      }).join('')
      + '</div>';
  }

  window.UserShop = {
    TABS: TABS,
    money: money,
    quotaText: quotaText,
    esc: esc,
    tabOf: tabOf,
    groupByTab: groupByTab,
    groupByPrice: groupByPrice,
    defaultOf: defaultOf,
    groupHTML: groupHTML,
    cardHTML: cardHTML,
    markFeatured: markFeatured,
    tabsHTML: tabsHTML
  };
})();
