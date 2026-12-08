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

  /** 金额：分 → 元，固定两位 */
  function money(fen) {
    return (Math.round(+fen || 0) / 100).toFixed(2);
  }

  /**
   * 该用户买这个商品实际要付多少（分）
   *
   * ## 为什么卡片必须显示实付价而不是标价（2026-12-08）
   *
   * 同一个包对不同档位的用户是不同价：免费用户买「最高包」要付 2 倍
   * （见 internal/app/crosstier.go 的 crossTierFactors）。原先卡片只渲染
   * price_fen（标价），免费用户看到「¥9.80」、点下去收银台是「¥19.60」——
   * 这不是价格策略问题，是页面给了错的价格。
   *
   * 后端 products_public 早就下发了 pay_fen（按当前登录用户档位算过），
   * 只是前端一直没读。缺这个字段时退回 price_fen：老后端/未登录接口
   * 至少还能显示标价，不至于整张卡片没价。
   */
  function payFenOf(p) {
    const pay = +p.pay_fen;
    return pay > 0 ? pay : (+p.price_fen || 0);
  }

  /**
   * 商品版本标签（2026-12-08 新增「均衡版」）
   *
   * 同一价位现在有两个包：标准版（全峰标定）与均衡版（峰谷各半标定）。
   * 两者只有额度不同，价格一样——不标版本，用户看到「同名同价不同量」
   * 只会认为其中一个是错的。
   *
   * 判据用备注（导入时写入的版本事实），不用商品名：名字是管理员可改的
   * 展示文案，改一次标签就失效。
   */
  function versionTag(p) {
    return /峰谷各半版/.test(String((p && p.remark) || ''))
      ? '<span class="shop-ver">均衡版 · 额度更多</span>'
      : '';
  }

  // 额度数字的格式化与分项展示已迁到 user-shop-quota.js（2026-12-06）：
  // 本文件到 199 行，再加分项渲染就顶到 240 死线；且说明卡的对照表
  // 也要用同一套数字格式，放在本文件里会让 note 反向依赖 shop。
  const Q = window.ShopQuota;
  if (!Q) return; // 加载顺序错（见 shop.html 注释）时整块不注册，不抛错连坐页面
  const quotaText = Q.quotaText;

  /** 转义：商品名/描述来自后台，必须转义（防后台被注入时影响用户端）。
      用 common.js 的 App.esc（2026-12-07 重复代码自查：此处原有一份手写的
      同义实现，转义表与 App.esc 完全一致） */
  const esc = App.esc;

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
      // 2026-12-05：明确「每天 1000 万只够初级档」，否则用户会以为
      // 免费额度能调高级模型（实际按档位扣减，高级档根本扣不到日额度）。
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

  /**
   * 单张商品卡
   *
   * 设计（对齐 ui-design/cards.md）：
   *   · 一个焦点：价格 26px / 800 字重，其余全部降权
   *   · 底色分隔而非硬边框，深浅主题自动适配
   *   · 无渐变、无发光、无 emoji；推荐档只靠边框加重 + 底色微变
   *   · 售罄整体降透明到 .58，文字仍可读，按钮 disabled 但不消失
   */
  function cardHTML(p) {
    const stock = +p.stock || 0;
    const out = stock <= 0;
    // ## 2026-12-07 改为单一合计池
    //
    // 三项独立扣减会在「命中额度先耗尽」时把包停掉，而此时未命中/输出
    // 还剩一半以上——重度缓存用户（命中率 96%+）最先撞上这个墙，
    // 看到「还有 52% 却不能用」。产品决策：不再拆三项，改为单一合计池，
    // 合计扣完才停。
    //
    // 因此商品卡现在**只显示合计**。三项展示代码（partsHTML）保留但
    // 不再触发：存量已售出的分项包仍需按分项展示剩余量。
    const quota = Q.isParts(p) ? '' : quotaText(p.token_limit);
    const desc = (p.remark || '').trim();
    const cls = ['shop-card'];
    if (out) cls.push('is-out');
    if (p.__featured && !out) cls.push('is-featured');

    return '<div class="' + cls.join(' ') + '">'
      + (p.__featured && !out ? '<span class="shop-tag">推荐</span>' : '')
      + '<div class="shop-name">' + esc(p.name) + versionTag(p) + '</div>'
      + '<div class="shop-price">'
      +   '<span class="cur">¥</span>'
      +   '<span class="num">' + money(payFenOf(p)) + '</span>'
      + '</div>'
      // quotaText 返回的是**我们自己拼的 HTML**（数字 + 固定中文 + 一个
      // span 标签），不含任何用户输入：token_limit 是整数、单位是常量。
      // 所以这里不套 esc——套了会把 <span> 转成字面文本，精确值就只剩
      // 一行小字而没有样式。安全边界在上游：数值已 Math.floor 成整数。
      + (quota ? '<div class="shop-quota"><b>' + quota + '</b> token</div>' : '')
      + (Q.isParts(p) ? Q.partsHTML(p) : '')
      + (desc ? '<div class="shop-desc">' + esc(desc) + '</div>' : '')
      + '<div class="shop-stock">' + (out ? '已售罄' : '剩余 ' + stock + ' 份') + '</div>'
      // data-amount：支付方式弹窗要显示「商品名 · ¥金额」，
      // 让用户在选扫码还是拉起 App 之前确认自己买的是哪一档
      + '<button type="button" class="shop-buy" data-buy="' + (+p.id) + '"'
      +   ' data-name="' + esc(p.name) + '"'
      +   ' data-amount="' + payFenOf(p) + '"'
      // data-kind：购买处据此判断「买的是额度包还是余额」——
      // 额度包要先确认退款规则，余额充值不需要（见 user-shop-buy.js）
      +   ' data-kind="' + esc(p.kind || '') + '"'
      +   (out ? ' disabled' : '') + '>'
      +   (out ? '已售罄' : '立即购买')
      + '</button>'
      + '</div>';
  }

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
