/* ============================================================
   额度包定价换算器（plan-pricing.js）

   后台建额度包时用：填售价 → 自动算出该给多少 token（或反过来）。

   ## 为什么单独一个文件

   这套换算前端（admin-products-form）与用户端说明卡
   （user-shop-plan-note）都要用，公式必须只有一份。两份实现迟早漂移，
   而漂移的后果是「后台按 A 算、用户看到 B 算」，对账时无从解释。

   ## 计算基准（与后端 app/billingchannel.go 同源）

   峰谷均值单价（元/百万 token）：
     输入 (1.60+0.80)/2 = 1.20
     输出 (6.40+3.20)/2 = 4.80
     缓存 (0.032+0.016)/2 = 0.024

   流量假设：缓存命中率 90%，输出占输入 0.55%。

   计费 token = 未命中输入 + 输出 + 缓存/10

   依赖：无（纯函数，可单独 require 测试）
   ============================================================ */
'use strict';

window.PlanPricing = (() => {
  // 峰价与谷价（元 / 百万 token），来源 price_rules 的 DeepSeek Flash
  const PEAK = { in: 1.6, out: 6.4, cache: 0.032 };
  const OFF = { in: 0.8, out: 3.2, cache: 0.016 };

  const HIT = 0.90;        // 缓存命中率
  const OUT_RATIO = 0.0055; // 输出占输入比例
  const CACHE_DIV = 10;    // 缓存按 1/10 计入额度

  /** 峰谷均值单价 */
  const AVG = {
    in: (PEAK.in + OFF.in) / 2,
    out: (PEAK.out + OFF.out) / 2,
    cache: (PEAK.cache + OFF.cache) / 2,
  };

  /** 每百万原始 token 的真实成本（元） */
  function costPerMillionRaw() {
    return (1 - HIT) * AVG.in + HIT * AVG.cache + OUT_RATIO * AVG.out;
  }

  /** 每 1 个原始 token 折成多少计费 token */
  function billingRatio() {
    return (1 - HIT) + OUT_RATIO + HIT / CACHE_DIV;
  }

  /** 按量付费折合「每百万计费 token」多少钱（元） */
  function paygPerMillionBilling() {
    return costPerMillionRaw() / billingRatio();
  }

  /**
   * 各档位的目标折扣（相对按量付费）
   *
   * 为什么初级档折扣更小：档位越高 token 单价越优是产品设计，
   * 初级档是「入门价」，不需要给到最低。
   */
  const TIER_DISCOUNT = { 1: 0.70, 2: 0.60, 4: 0.60, 8: 0.60 };

  /** 某档位的目标折扣（未知档位按 0.60） */
  function discountFor(tierMask) {
    return TIER_DISCOUNT[+tierMask] || 0.60;
  }

  /**
   * 售价 → 应给多少 token（计费 token）
   *
   * @param {number} priceFen  售价（分）
   * @param {number} tierMask  解锁档位掩码（1/2/4/8）
   * @returns {number} 计费 token 数（已向上取整到万位）
   *
   * 向上取整而不是四舍五入：多给一点对用户有利，少给会让人发现
   * 「按你的公式算出来是 1630 万，怎么只给了 1629 万」。
   */
  function tokensForPrice(priceFen, tierMask) {
    const price = (+priceFen || 0) / 100;
    if (price <= 0) return 0;
    const unit = paygPerMillionBilling() * discountFor(tierMask);
    const need = price / unit * 1e6;
    return Math.ceil(need / 10000) * 10000;
  }

  /**
   * token → 建议售价（元）
   *
   * @param {number} tokens    计费 token 数
   * @param {number} tierMask  解锁档位掩码
   * @returns {number} 元（保留两位小数）
   */
  function priceForTokens(tokens, tierMask) {
    const t = +tokens || 0;
    if (t <= 0) return 0;
    const unit = paygPerMillionBilling() * discountFor(tierMask);
    const yuan = t / 1e6 * unit;
    return Math.round(yuan * 100) / 100;
  }

  /**
   * 这个售价 + token 组合实际相当于按量付费的多少
   *
   * @returns {{ratio:number, perMillion:number, paygPerMillion:number}}
   *   ratio < 1 表示比按量便宜
   */
  function analyze(priceFen, tokens) {
    const price = (+priceFen || 0) / 100;
    const t = +tokens || 0;
    const payg = paygPerMillionBilling();
    if (!price || !t) return { ratio: 0, perMillion: 0, paygPerMillion: payg };
    const perMillion = price / (t / 1e6);
    return { ratio: perMillion / payg, perMillion, paygPerMillion: payg };
  }

  return {
    PEAK, OFF, AVG, HIT, OUT_RATIO,
    costPerMillionRaw, billingRatio, paygPerMillionBilling,
    TIER_DISCOUNT, discountFor, tokensForPrice, priceForTokens, analyze,
  };
})();
