/* ============================================================
   用户端 · 额度数字与分项额度展示（user-shop-quota.js）

   ## 2026-12-07 口径：一个合计池，不再拆三项

   产品决策改为**单一合计池**：商品只有 token_limit（token 总数），
   tokens_hit/miss/out 全为 0。扣减按 app.PlanTokens =
   输入（含缓存命中）+ 输出，**合计扣完才停**。
   缓存命中不打折（2026-12-07 定稿）：卡上的数字就是可用 token 数。

   为什么改：以前三项分开计量，哪一项先用完就把包停掉。重度缓存用户
   （命中率 96%+）最先撞上「命中额度耗尽」这堵墙——实测中级包在第 6381
   次调用就停，此时未命中还剩 52%、输出还剩 3%，用户看到的是「我明明
   还有额度却不能用」。合计池没有这个问题：用多少扣多少，扣完才停。

   所以商品卡现在只显示一个合计数字（quotaText），不再列三项。

   ## 那 partsHTML 还留着干什么

   改造前已发出的**存量分项包**仍按三项记账（后端 ConsumeParts 保留，
   只为兼容这些包，当前库里 0 份）。这类包若不显示三项，用户就看不到
   到底是哪一项在掉；所以展示保留，但末句必须点明它是存量分项包，
   不能把新口径的合计池说法套到它头上。

   ## 为什么单独一个文件

   user-shop.js 已到 199 行（目标线 200），再塞进去会顶到死线；
   而且「额度数字怎么读」与「卡片怎么拼」是两件事——本文件的
   quotaText 还要被说明卡的表格复用（user-shop-plan-note.js）。
   本文件无副作用、不发请求，必须在 user-shop.js 之前加载。
   ============================================================ */
(function () {
  'use strict';

  /**
   * token 数 → 可读额度文案（单位对齐中文习惯：亿 / 万）
   *
   * 从 user-shop.js 原样迁来，**逻辑逐字不变**：额度单位的显示口径
   * 不能因为这次加分区而变样，否则「只是加了展示」在用户眼里就成了
   * 「额度被改了」。
   */
  function quotaText(n) {
    n = Math.floor(+n || 0);
    if (n <= 0) return '';
    // ## 2026-12-08 加括号精确值（需求方原话）
    //
    // 「像那种上亿的你最好用一个括号把具体数值给它」。
    //
    // 原因：只写「1.08 亿」用户没法自己验算——他拿公式算出来 108,383,101，
    // 页面上看到的是「1.08 亿」，两者对不上就会怀疑系统在含糊其辞。
    // 括号里的原数是他唯一能核对的锚点。
    //
    // 括号部分用 <span class="qn-exact"> 单独标出来，样式上压小压淡：
    // 量级（亿/万）是给人一眼读的，精确值是给愿意算的人核对的，两者
    // 视觉权重必须不同，否则卡片会被一串数字塞满。
    const exact = n.toLocaleString('en-US');
    if (n >= 1e8) {
      const v = n / 1e8;
      const big = (Number.isInteger(v) ? v : v.toFixed(2)) + ' 亿';
      return big + '（<span class="qn-exact">' + exact + '</span>）';
    }
    if (n >= 1e4) {
      const v = n / 1e4;
      const big = (Number.isInteger(v) ? v : v.toFixed(0)) + ' 万';
      return big + '（<span class="qn-exact">' + exact + '</span>）';
    }
    return exact;
  }

  /** 去掉浮点尾零：「4522.0」→「4522」，「4522.6」保持原样 */
  function trimZero(v) {
    return String(+v.toFixed(1));
  }

  /**
   * 分项额度单项文案：一律保留 1 位小数
   *
   * 与 quotaText 的差别只在精度：三项是「这一项还剩多少」的精确值，
   * 压成整数万会让人算不平（三项之和 ≠ 卡片上的合计）。
   * 不足 1 万时用千分位而不是裸数字——「753769」这种长串用户读不出
   * 量级，也容易被当成页面出错。
   */
  function partText(n) {
    n = Math.floor(+n || 0);
    if (n <= 0) return '0';
    if (n >= 1e8) return trimZero(n / 1e8) + ' 亿';
    if (n >= 1e4) return trimZero(n / 1e4) + ' 万';
    return n.toLocaleString('en-US');
  }

  /**
   * 是否分项商品（= 改造前发出的存量分项包）
   *
   * 判据必须与后端 app.Product.HasParts 一致：三项非全 0。
   * 前端不能看 token_limit——分项商品的 token_limit 是三项之和的镜像，
   * 合计池商品也有值，两者无法区分（见 internal/app/product_parts.go）。
   *
   * 2026-12-07 起新卖的包三项全 0，因此本函数对新包恒为 false，
   * 商品卡走「只显示合计」的分支；返回 true 的只剩存量分项包。
   */
  function isParts(p) {
    if (!p) return false;
    return (+p.tokens_hit || 0) > 0 || (+p.tokens_miss || 0) > 0 || (+p.tokens_out || 0) > 0;
  }

  /**
   * 商品属于哪个版本（"0" 谷价版 / "50" 均衡版 / "100" 全峰版）
   *
   * 判据与后端 app.PlanVersionOfRemark 一致：看备注里的版本标记子串，
   * 不看商品名（名字是管理员可改的展示文案，备注是导入时写入的版本事实）。
   * **谷价版优先判**：若备注同时含「峰谷各半版」与「谷价版」，判成谷价
   * ——方向是收紧（峰时完全不能用），乱序放宽会让峰时成本假设失效。
   *
   * ## 为什么只在这里定义
   *
   * 购买页有六处要判版本：卡片标签、同价排序、变量表的 B 值、计划说明、
   * 对比弹窗、自定义换算。判据写多遍时，改一处漏两处，表现是「卡片说
   * 谷价版、变量表按标准版算」——用户拿计算器一验就对不上。本文件是
   * 最早加载的纯格式化模块（无副作用），放这里不会形成循环依赖。
   */
  function versionOf(p) {
    const r = String((p && p.remark) || '');
    if (/谷价版/.test(r)) return '0';
    if (/峰谷各半版/.test(r)) return '50';
    return '100';
  }

  /** 该商品是否是「谷价版」（只能谷时用） */
  function isValley(p) {
    return versionOf(p) === '0';
  }

  /** 该商品是否是「峰谷各半版」（均衡版） */
  function isBalanced(p) {
    return versionOf(p) === '50';
  }

  /**
   * 版本排序键：全峰版 0 / 均衡版 1 / 谷价版 2（额度从少到多）。同价三版
   * 必须固定先后（按数据库顺序排会刷新一次换一个位置），判据走 versionOf。
   */
  function versionOrder(p) {
    const v = versionOf(p);
    if (v === '0') return 2;
    if (v === '50') return 1;
    return 0;
  }

  /** 三项的标签与取值顺序固定：与后台表单、额度包面板保持同一顺序 */
  const PARTS = [
    ['命中输入', 'tokens_hit'],
    ['未命中输入', 'tokens_miss'],
    ['输出', 'tokens_out']
  ];

  /**
   * 商品卡的额度区（仅存量分项包）
   *
   * 三项竖排而不是用「/」挤一行：卡片在窄屏只有一列、宽屏三列，
   * 一行塞三个「4522.6 万」在手机上必然折行成乱序，竖排任何宽度都成立。
   *
   * 末句是这块的**免责说明**，不是装饰：2026-12-07 起新包是一个合计池、
   * 扣完才停，而存量分项包仍是三项分别记账。两种包在货架上长得一样，
   * 用户只能靠这句话分清自己买的是哪一种——不写，存量包用户会以为
   * 自己的包也是合计池；写错成「新包也按三项分别记账」，又会让新
   * 用户按错误的用量预期规划。所以只陈述事实，不下「用完即停」的
   * 结论（那是历史口径，已作废）。
   */
  function partsHTML(p) {
    // 合计：token_limit 是三项之和的**镜像**（由后端 mirrorTokenLimit
    // 强制算出），两者恒等；读镜像列可以避免前端因为字段缺失算出一个
    // 偏小的数。
    //
    // 措辞用「合计」而非「总额度」：这是存量分项包的三个数之和，
    // 不是能一口气跑满的池子；叫总额度会让存量包用户以为可以按它规划。
    const total = +p.token_limit || 0;
    return '<div class="shop-quota shop-quota-parts">'
      + PARTS.map(function (x) {
        return '<div class="sq-row">'
          + '<span class="sq-k">' + x[0] + '</span>'
          + '<span class="sq-v">' + partText(p[x[1]]) + '</span>'
          + '</div>';
      }).join('')
      + '<div class="sq-row sq-total">'
      + '<span class="sq-k">合计</span>'
      + '<span class="sq-v">' + partText(total) + '</span>'
      + '</div>'
      + '</div>'
      + '<p class="shop-quota-note">存量分项额度包：三项分别记账；新包已合并为一个合计池</p>';
  }

  window.ShopQuota = {
    quotaText: quotaText,
    versionOf: versionOf,
    versionOrder: versionOrder,
    isValley: isValley,
    isBalanced: isBalanced,
    partText: partText,
    isParts: isParts,
    partsHTML: partsHTML
  };
})();
