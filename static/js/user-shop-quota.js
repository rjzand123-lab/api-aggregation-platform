/* ============================================================
   用户端 · 额度数字与分项额度展示（user-shop-quota.js）

   ## 为什么必须有这个模块（2026-12-06）

   产品规则总纲 4.1 是硬性要求：每个包必须分项列示额度，不得混成
   一个「综合 token」数字。原因在 docs/token-plan/四档包模板.md 第七节：
   三项额度是**独立扣减**的，只让模型生成、不喂长上下文的用户，
   输出额度（753,769）用完就停——他实际只能产出 1.5% 的 token 数。
   （33.2% 是等价总量口径，只决定「算不算用尽」，不是用户感受到的量；
   两个数都对但含义不同，别混用。详见四档包模板第七节。）
   卡片上只写「约合 5025 万 token」，这类用户会觉得被骗。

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
   * 从 user-shop.js 原样迁来，**逻辑逐字不变**：历史商品（三项全 0）
   * 的总额度显示不能因为这次加分区而变样，否则「只是加了分项」
   * 在用户眼里就成了「额度被改了」。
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

  /** 去掉浮点尾零：「4522.0」→「4522」，「4522.6」保持原样 */
  function trimZero(v) {
    return String(+v.toFixed(1));
  }

  /**
   * 分项额度单项文案：一律保留 1 位小数
   *
   * 与 quotaText 的差别只在精度：三项是「这一项能跑多少」的精确值，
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
   * 是否分项商品
   *
   * 判据必须与后端 app.Product.HasParts 一致：三项非全 0。
   * 前端不能看 token_limit——分项商品的 token_limit 是三项之和的镜像，
   * 历史商品也有值，两者无法区分（见 internal/app/product_parts.go）。
   */
  function isParts(p) {
    if (!p) return false;
    return (+p.tokens_hit || 0) > 0 || (+p.tokens_miss || 0) > 0 || (+p.tokens_out || 0) > 0;
  }

  /** 三项的标签与取值顺序固定：与后台表单、额度包面板保持同一顺序 */
  const PARTS = [
    ['命中输入', 'tokens_hit'],
    ['未命中输入', 'tokens_miss'],
    ['输出', 'tokens_out']
  ];

  /**
   * 商品卡的额度区（仅分项商品）
   *
   * 三项竖排而不是用「/」挤一行：卡片在窄屏只有一列、宽屏三列，
   * 一行塞三个「4522.6 万」在手机上必然折行成乱序，竖排任何宽度都成立。
   *
   * 说明句「三项独立计量，任一项用完即停」不是装饰，是总纲 4.1 的
   * 硬性要求——没有这句话，用户按总额度规划用量，先耗尽的那一项
   * 会让包提前停用，而他完全不知道是哪一项。
   */
  function partsHTML(p) {
    // 合计（2026-12-06 需求方要求）：用户需要一个「这个包总共多少」的
    // 标量，否则三项列出来之后反而不知道总量。
    //
    // 用 token_limit 而不是三项相加：它是三项之和的**镜像**（由后端
    // mirrorTokenLimit 强制算出），两者恒等；读镜像列可以避免前端
    // 因为字段缺失算出一个偏小的数。
    //
    // 措辞用「合计」而非「总额度」：三项独立扣减下没有「总额度」这个
    // 概念（合计值不可直接消费，任一项用完就停），叫总额度会让用户
    // 以为是个能跑满的池子。合计只用于让用户对量级有概念。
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
      + '<p class="shop-quota-note">三项独立计量，任一项用完即停</p>';
  }

  window.ShopQuota = {
    quotaText: quotaText,
    partText: partText,
    isParts: isParts,
    partsHTML: partsHTML
  };
})();
