/* ============================================================
   用户端 · 商品卡片的 HTML（user-shop-card.js，2026-12-08 拆出）

   从 user-shop.js 拆出：那边 240 行已顶死线，而卡片要补「每百万 token
   单价、比按量省多少、包用完怎么办、哪些模型能用」四类信息，必然超。

   拆的依据是职责：user-shop.js 管 TAB 定义与分组（页面的骨架），
   本文件只管「一张卡长什么样」（纯格式化，无状态、不发请求）。

   ## 卡片为什么要写这么多（2026-12-08 需求方原话）

   「我觉得这些额度包可以写得再详细一点啊，太过于简陋了现在」。

   原来一张卡只有：名字、价格、额度、备注、剩余份数。用户看完仍然不知道
   三件事：**贵不贵**（没有可比单价）、**值不值**（不知道比按量省多少）、
   **用完了会怎样**（停下还是继续扣钱）。这三件事恰好是买之前最该知道的。

   所以每张卡补四行：

     折合单价    ¥0.0904 / 百万 token   ← 唯一能横向比的数
     比按量省    45%                     ← 后端算好的 save_percent
     用完即停 / 继续扣余额               ← 密钥开关决定，不是包决定
     可用模型    deepseek-flash 等        ← 这一档实际挂的模型

   ## 为什么「能跑多少次对话」不写

   需求方明确否决（2026-12-08）：「1. 不。」——按一次对话 5000 token 估算
   出的「2 万次」看着唬人，但真实用量差别极大（有人一次贴十万字），
   写出来是拿一个假精确的数字替代真实判断。只给 token 数。

   依赖：window.ShopQuota（额度格式化）、App.esc
   ============================================================ */
'use strict';

window.UserShopCard = (() => {
  const Q = window.ShopQuota;
  const esc = App.esc;

  /** 金额：分 → 元，固定两位 */
  function money(fen) {
    return (Math.round(+fen || 0) / 100).toFixed(2);
  }

  /**
   * 该用户买这个商品实际要付多少（分）
   *
   * 2026-12-08 起商品不再按买家档位加价，pay_fen 与 price_fen 相等。
   * 仍优先读 pay_fen：它是「后端认定的实付」，一旦将来恢复按档定价，
   * 卡片会自动跟上，不会出现「卡片标价、收银台加价」的错位。
   */
  function payFenOf(p) {
    const pay = +p.pay_fen;
    return pay > 0 ? pay : (+p.price_fen || 0);
  }

  /**
   * 商品版本标签（2026-12-08 新增「均衡版」，2026-12-11 新增「谷价版」）
   *
   * 同一价位现在有三个包：标准版（全峰标定）、均衡版（峰谷各半标定）与
   * 谷价版（全谷价标定）。价格相同、额度不同——不标版本，用户看到
   * 「同名同价不同量」只会认为其中一个是错的。
   *
   * 判据用备注（导入时写入的版本事实），不用商品名：名字是管理员可改的
   * 展示文案，改一次标签就失效。
   */
  function versionTag(p) {
    if (!p) return '';
    if (Q.isValley(p)) {
      return '<span class="shop-ver shop-ver-valley">谷价版 · 额度更多 · 仅谷时可用</span>';
    }
    if (Q.isBalanced(p)) {
      return '<span class="shop-ver">均衡版 · 额度更多</span>';
    }
    return '';
  }

  /**
   * 折合单价（元 / 百万 token）
   *
   * 这是整张卡里唯一能让用户横向比较的数——「¥9.80 给 1.08 亿」和
   * 「¥19.60 给 6623 万」哪个划算，心算不出来，换成单价一眼就明白。
   *
   * 后端已下发 unit_price，但这里自己算一遍并**优先用后端的值**：
   * 两者不一致说明 token_limit 与 price_fen 有一处漂移，那种情况下
   * 页面显示后端认定的数更安全（它是下单时的口径）。
   */
  function unitPrice(p) {
    const u = +p.unit_price;
    if (u > 0) return u;
    const tok = +p.token_limit || 0;
    if (!(tok > 0)) return 0;
    return payFenOf(p) / 100 / (tok / 1e6);
  }

  /** 一行「标签 + 值」，供卡片信息区复用 */
  function row(k, v, cls) {
    return '<div class="shop-row' + (cls ? ' ' + cls : '') + '">'
      + '<span class="shop-row-k">' + esc(k) + '</span>'
      + '<span class="shop-row-v">' + v + '</span>'
      + '</div>';
  }

  /**
   * 卡片的信息区：单价 / 省多少 / 用完怎么办
   *
   * @param {object} p 商品
   * @returns {string} 无可用数据时返回空串（不编数字）
   */
  function infoHTML(p) {
    if (p.kind !== 'quota') return '';
    const rows = [];

    // ① 折合单价：唯一的横向可比数
    const unit = unitPrice(p);
    if (unit > 0) {
      rows.push(row('折合单价', '<b>¥' + unit.toFixed(4) + '</b>'
        + '<span class="shop-row-sub"> / 百万 token</span>'));
    }

    // ② 比按量省多少：后端已按商品档位算好（save_percent）
    //
    // 这个数只在 >0 时显示。不显示负数：那意味着包的单价高于按量，
    // 是定价出了问题，应该在后台修，而不是在用户页面上写「贵 12%」。
    const save = +p.save_percent;
    if (save > 0) {
      rows.push(row('比同档按量省',
        '<b class="shop-save">' + save + '%</b>'
        + '<span class="shop-row-sub"> · ¥'
        + (+p.payg_unit_price > 0 ? (+p.payg_unit_price).toFixed(4) : '—')
        + '/百万</span>'
        + '<span class="shop-row-sub"> · 97%命中/0.5%输出'
        + (Q.isValley(p) ? '/谷价'
          : Q.isBalanced(p) ? '/峰谷各半' : '/全峰') + '</span>'));
    }

    // ③ 用完之后：这是买之前最该知道的一件事，原来完全没写
    //
    // 行为由**密钥上的开关**决定（见 app/billing_part3.go 的 BillingGate），
    // 不是由包决定。默认是「用完即停」，用户可以自己在密钥设置里改成
    // 继续扣余额。写成「由你的密钥设置决定」而不是给一个确定答案，
    // 是因为同一账号下不同密钥可以有不同设置。
    rows.push(row('用完之后', '由你的密钥设置决定：'
      + '<b>用完即停</b>（默认）或 <b>继续扣余额</b>'));

    // ④ 剩余份数放最后：它是库存信息，不影响「值不值」的判断
    return '<div class="shop-rows">' + rows.join('') + '</div>';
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
    const quota = Q.isParts(p) ? '' : Q.quotaText(p.token_limit);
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
      + infoHTML(p)
      + (desc ? '<div class="shop-desc">' + esc(desc) + '</div>' : '')
      + '<div class="shop-stock">' + (out ? '已售罄' : '剩余 ' + stock + ' 份') + '</div>'
      + (p.compare ? '<button type="button" class="shop-compare" data-compare="'
        + (+p.id) + '">对比：买包 / 按量 / 官方</button>' : '')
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

  return { cardHTML: cardHTML, payFenOf: payFenOf, versionTag: versionTag, infoHTML: infoHTML, money: money };
})();
