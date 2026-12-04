/* ============================================================
   用户端 · 购买商品（user-shop.js）

   独立成页（2026-12-04）。原先是钱包页里的一块卡片，
   夹在签到/额度包/消费统计中间，用户根本找不到入口。

   职责：拉商品 → 分组 → 渲染卡片 → 点购买弹支付。
   不负责支付本身（在 user-wallet-shop-pay.js）。

   后端：GET /api/user.php?route=products_public
         → { items:[{ id,name,kind,price_fen,stock,token_limit,
                      expire_days,tier_mask,sold,remark }] }
         **stock=0 的也会返回**，前端负责显示「已售罄」并禁用按钮：
         直接过滤掉会让用户以为商品下架，那是完全不同的观感。

   ## 描述文案一律来自后台（2026-12-04 需求）

   需求原话：「那个描述不要明说有哪些，或者这个描述改成管理员后台可配置」。

   所以这里**不再硬编码任何渠道名或话术**：
     - 商品名、价格、额度、剩余份数、描述 —— 全部由管理员在后台填写
     - 前端只做格式化（金额、token 单位），不写死任何业务文案
     - 描述为空就不显示那一行，不塞默认话术

   为什么这样更好：渠道会变（Trae/WorkBuddy 今天在，明天可能换），
   写死在前端等于每次换渠道都要改代码、发版本、清缓存。
   ============================================================ */
(function () {
  'use strict';

  /** 金额：分 → 元，固定两位 */
  function money(fen) {
    return (Math.round(+fen || 0) / 100).toFixed(2);
  }

  /**
   * token 数 → 可读额度文案
   *
   * 单位规则（对齐中文习惯，不用 K/M 这类英文缩写）：
   *   1 亿 = 1e8，1 万 = 1e4
   * 整数时不带小数（「1 亿」而不是「1.0 亿」），避免看起来像估算值。
   */
  function quotaText(n) {
    n = Math.floor(+n || 0);
    if (n <= 0) return '';
    if (n >= 1e8) {
      const v = n / 1e8;
      return (Number.isInteger(v) ? v : v.toFixed(1)) + ' 亿';
    }
    if (n >= 1e4) {
      const v = n / 1e4;
      return (Number.isInteger(v) ? v : v.toFixed(0)) + ' 万';
    }
    return String(n);
  }

  /** 分组：充值 / 额度包 —— 两类决策逻辑不同，混排会让用户比错对象 */
  function groupOf(p) {
    return p.kind === 'topup' ? 'topup' : 'pack';
  }

  /** 单张商品卡 */
  function cardHTML(p) {
    const stock = +p.stock || 0;
    const out = stock <= 0;
    const quota = quotaText(p.token_limit);
    const desc = (p.remark || '').trim();
    // 「推荐」标记：额度最大且未售罄的那一档。
    // 不用后端加字段——推荐是纯展示逻辑，加字段就要加迁移与后台勾选，
    // 收益远小于成本。
    const cls = ['shop-card'];
    if (out) cls.push('is-out');
    if (p.__featured && !out) cls.push('is-featured');

    return '<div class="' + cls.join(' ') + '">'
      + '<div class="shop-name">' + esc(p.name) + '</div>'
      + '<div class="shop-price">'
      +   '<span class="cur">¥</span>'
      +   '<span class="num">' + money(p.price_fen) + '</span>'
      + '</div>'
      + (quota ? '<div class="shop-quota">额度 <b>' + esc(quota) + '</b> token</div>' : '')
      + (desc ? '<div class="shop-desc">' + esc(desc) + '</div>' : '')
      + '<div class="shop-stock">' + (out ? '已售罄' : '剩余 ' + stock + ' 份') + '</div>'
      + '<button type="button" class="shop-buy" data-buy="' + (+p.id) + '"'
      +   ' data-name="' + esc(p.name) + '"'
      +   (out ? ' disabled' : '') + '>'
      +   (out ? '已售罄' : '购买')
      + '</button>'
      + '</div>';
  }

  /** 转义：商品名/描述来自后台，必须转义（防后台被注入时影响用户端） */
  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }

  /** 一组商品 */
  function groupHTML(title, hint, items) {
    if (!items.length) return '';
    return '<section class="shop-group">'
      + '<div class="shop-group-head"><h2>' + esc(title) + '</h2>'
      + (hint ? '<span>' + esc(hint) + '</span>' : '') + '</div>'
      + '<div class="shop-grid">' + items.map(cardHTML).join('') + '</div>'
      + '</section>';
  }

  /**
   * 标记「推荐」档
   *
   * 规则：每个分组内额度最大、且未售罄的那个。
   * 刻意不做「销量最高」或「性价比最优」——前者需要真实销量，
   * 后者是主观判断，都会让标记失去意义。
   */
  function markFeatured(items) {
    const byGroup = {};
    items.forEach(function (p) {
      const g = groupOf(p);
      (byGroup[g] = byGroup[g] || []).push(p);
    });
    Object.keys(byGroup).forEach(function (g) {
      const cands = byGroup[g].filter(function (p) { return (+p.stock || 0) > 0; });
      if (!cands.length) return;
      // 取额度最大；额度相同（如充值都是 0）则取价格最低的那档
      cands.sort(function (a, b) {
        const d = (+b.token_limit || 0) - (+a.token_limit || 0);
        return d !== 0 ? d : (+a.price_fen || 0) - (+b.price_fen || 0);
      });
      cands[0].__featured = true;
    });
  }

  window.UserShop = {
    money: money,
    quotaText: quotaText,
    esc: esc,
    groupOf: groupOf,
    cardHTML: cardHTML,
    groupHTML: groupHTML,
    markFeatured: markFeatured
  };
})();
