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
   * 标记「推荐」档
   *
   * 规则：每个 TAB 内额度最大、且未售罄的那个。
   * 刻意不做「销量最高」或「性价比最优」——前者需要真实销量，
   * 后者是主观判断，都会让标记失去意义。
   *
   * 余额 TAB 没有额度概念（token_limit 全为 0），规则退化为
   * 「价格最高的那个」会变成「推荐最贵的」，所以余额 TAB 不标推荐。
   */
  function markFeatured(items) {
    const groups = groupByTab(items);
    TABS.forEach(t => {
      if (t.key === 'topup') return; // 余额不标推荐
      const cands = (groups[t.key] || []).filter(p => (+p.stock || 0) > 0);
      if (!cands.length) return;
      cands.sort((a, b) => {
        const d = (+b.token_limit || 0) - (+a.token_limit || 0);
        return d !== 0 ? d : (+a.price_fen || 0) - (+b.price_fen || 0);
      });
      cands[0].__featured = true;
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
    cardHTML: cardHTML,
    markFeatured: markFeatured,
    tabsHTML: tabsHTML
  };
})();
