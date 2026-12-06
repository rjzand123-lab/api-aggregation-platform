/* ============================================================
   额度包定价换算器（plan-pricing.js）

   后台建额度包时用：填售价 → 自动算出该给多少 token（或反过来）。

   ## 为什么单独一个文件

   这套换算前端（admin-products-plan-calc）与用户端说明卡
   （user-shop-plan-note）都要用，公式必须只有一份。两份实现迟早漂移，
   而漂移的后果是「后台按 A 算、用户看到 B 算」，对账时无从解释。

   ## 价格从哪来（2026-12-06 改造）

   本文件**不再持有任何价格常量**。

   旧实现把 Flash 峰谷价写死成
     PEAK = {in:1.6, out:6.4, cache:0.032}
     OFF  = {in:0.8, out:3.2, cache:0.016}
   2026-12-06 price_rules 改成八折（1.28/5.12/0.0256）后这里没跟着改，
   于是同一套公式算出两个数：

     plan-pricing.js 口径 → 0.8593 元/百万计费 token
     price_rules 实际   → 0.7448 元/百万计费 token

   漂移 15.4%，后果是后台按旧价标定的 token_limit 比应有值少 13.3%，
   用户按页面说明复算也对不上。根因不是「常量写错了」，而是
   **价格被写在前端**——所以修法是把价格移回后端。

   现在基准价由 GET ?route=plan_pricing 下发（见 app/planpricing.go），
   本文件只保留纯公式，并在 setBasis() 后按新价重算。未拿到基准价时
   **不猜**：所有金额函数返回 0，界面显示「换算依据加载中」而不是错数。

   ## 峰谷权重（2026-12-06）

   旧实现各取一半（隐含峰时占 50%）。真实峰时由后端 billingPeakHours
   决定：工作日 9-12 + 14-18 共 7 小时/天，周末全天空闲 → 20.83%。
   各取一半把峰权重放大 140%，Flash 单价高估 15.6%、mimo 系高估 140%。
   现在峰占比由后端下发（peak_share），前端不再假设 50%。

   依赖：无（纯函数，可单独 require 测试）
   ============================================================ */
'use strict';

window.PlanPricing = (() => {
  // ---- 兜底默认值（**只在测试与降级时用，绝不当成真实价格**）----
  //
  // 命中率与输出比是「估算假设」而不是「价格」，可以留默认值：
  // 它们是产品决策（需求方指定 90%），不随上游调价变动。
  // 价格则一律没有默认值——没有基准价就算不出钱，见 setBasis。
  const HIT = 0.90;          // 缓存命中率（后端 planEstimateCacheHit 会覆盖）
  const OUT_RATIO = 0.0055;  // 输出占输入比例（后端 planEstimateOutputRatio 会覆盖）
  const CACHE_DIV = 10;      // 缓存按 1/10 计入额度（后端 tokenPlanCacheDivisor 会覆盖）

  // 峰时占比兜底：由后端算好下发（billingPeakHours 实算 = 20.83%）。
  // 拿不到时给 0 —— 即「全按谷价算」，那是最低可能的挂牌价，方向安全。
  const PEAK_SHARE_FALLBACK = 0;

  /**
   * 各档位的目标折扣（相对按量付费）
   *
   * 为什么初级档折扣更小：档位越高 token 单价越优是产品设计，
   * 初级档是「入门价」，不需要给到最低。
   *
   * 这是**产品决策**，不是从 DB 读的：它决定「卖给用户多便宜」，
   * 而不是「上游多少钱」。改它属于改定价，需要人确认。
   */
  const TIER_DISCOUNT = { 1: 0.70, 2: 0.60, 4: 0.60, 8: 0.60 };

  /** 当前生效的基准（由 setBasis 填入；null = 还没拿到） */
  let basis = null;

  /** 当前价格快照（元/百万原始 token），由 basis 派生 */
  let price = null;

  /**
   * 把后端下发的基准写进来
   *
   * @param {object} b  GET ?route=plan_pricing 的返回
   *   { available, peak:{input,output,cached}, offpeak:{...},
   *     has_offpeak, peak_share, cache_hit, output_ratio, cache_divisor }
   * @returns {boolean} 是否可用（false 时所有金额函数返回 0）
   *
   * ## 为什么按字段逐个校验而不是 if (b && b.peak)
   *
   * 契约写错一个键名（例如 peak.cached 写成 peak.cache）时，朴素写法会
   * 拿到 undefined，然后 NaN 一路传染到「售价 → token」的取整结果上，
   * 界面上出现 token_limit = NaN。逐个 Number.isFinite 校验能立刻失败，
   * 让上层走「换算依据加载中」的降级文案。
   */
  function setBasis(b) {
    basis = null;
    price = null;
    if (!b || b.available === false) return false;
    const peak = b.peak || {};
    const off = b.offpeak || {};
    const nums = [peak.input, peak.output, peak.cached, off.input, off.output, off.cached];
    if (!nums.every(v => Number.isFinite(+v))) return false;
    // 峰价三档全 0 说明后端没配价（price_rules 默认值），按不可用处理
    if (+peak.input === 0 && +peak.output === 0 && +peak.cached === 0) return false;

    const share = Number.isFinite(+b.peak_share)
      ? Math.min(1, Math.max(0, +b.peak_share)) : PEAK_SHARE_FALLBACK;
    const hit = Number.isFinite(+b.cache_hit) ? Math.min(1, Math.max(0, +b.cache_hit)) : HIT;
    const outRatio = Number.isFinite(+b.output_ratio) && +b.output_ratio >= 0
      ? +b.output_ratio : OUT_RATIO;
    const div = Number.isFinite(+b.cache_divisor) && +b.cache_divisor > 0
      ? +b.cache_divisor : CACHE_DIV;

    basis = {
      model: b.model || '',
      peak: { input: +peak.input, output: +peak.output, cached: +peak.cached },
      offpeak: { input: +off.input, output: +off.output, cached: +off.cached },
      hasOffpeak: !!b.has_offpeak,
      peakShare: share,
      hit: hit, outRatio: outRatio, cacheDiv: div,
      // 后端算好的折算单价，供量级自检（前端公式应与之吻合）
      unitFromServer: Number.isFinite(+b.flash_unit_price) ? +b.flash_unit_price : null,
    };
    // 代表价 = 峰谷按真实占比加权（不是各取一半）
    const blend = (p, o) => share * p + (1 - share) * o;
    price = {
      input: blend(basis.peak.input, basis.offpeak.input),
      output: blend(basis.peak.output, basis.offpeak.output),
      cache: blend(basis.peak.cached, basis.offpeak.cached),
    };
    return true;
  }

  /** 是否已拿到可用的基准价（false 时金额函数返回 0，调用方应显示降级文案） */
  function ready() { return !!basis; }

  /** 当前基准（只读快照，供文案展示「按什么价折算」） */
  function currentBasis() { return basis; }

  /** 峰谷加权后的代表价（元/百万原始 token）；未就绪返回 null */
  function avgPrice() { return price; }

  /** 每百万原始 token 的成本（元）；未就绪返回 0 */
  function costPerMillionRaw() {
    if (!price || !basis) return 0;
    return (1 - basis.hit) * price.input
      + basis.hit * price.cache
      + basis.outRatio * price.output;
  }

  /** 每 1 个原始 token 折成多少计费 token */
  function billingRatio() {
    if (!basis) return 0;
    return (1 - basis.hit) + basis.outRatio + basis.hit / basis.cacheDiv;
  }

  /** 按量付费折合「每百万计费 token」多少钱（元）；未就绪返回 0 */
  function paygPerMillionBilling() {
    const br = billingRatio();
    if (br <= 0) return 0;
    return costPerMillionRaw() / br;
  }

  /** 某档位的目标折扣（未知档位按 0.60） */
  function discountFor(tierMask) {
    return TIER_DISCOUNT[+tierMask] || 0.60;
  }

  /**
   * 售价 → 应给多少 token（计费 token）
   *
   * @param {number} priceFen  售价（分）
   * @param {number} tierMask  解锁档位掩码（1/2/4/8）
   * @returns {number} 计费 token 数（已向上取整到万位）；基准未就绪返回 0
   *
   * 向上取整而不是四舍五入：多给一点对用户有利，少给会让人发现
   * 「按你的公式算出来是 1630 万，怎么只给了 1629 万」。
   */
  function tokensForPrice(priceFen, tierMask) {
    const unit = paygPerMillionBilling() * discountFor(tierMask);
    if (unit <= 0) return 0;
    const yuan = (+priceFen || 0) / 100;
    if (yuan <= 0) return 0;
    return Math.ceil(yuan / unit * 1e6 / 10000) * 10000;
  }

  /**
   * token → 建议售价（元）
   *
   * @param {number} tokens    计费 token 数
   * @param {number} tierMask  解锁档位掩码
   * @returns {number} 元（保留两位小数）；基准未就绪返回 0
   */
  function priceForTokens(tokens, tierMask) {
    const unit = paygPerMillionBilling() * discountFor(tierMask);
    if (unit <= 0) return 0;
    const t = +tokens || 0;
    if (t <= 0) return 0;
    return Math.round(t / 1e6 * unit * 100) / 100;
  }

  /**
   * 这个售价 + token 组合实际相当于按量付费的多少
   *
   * @returns {{ratio:number, perMillion:number, paygPerMillion:number, ready:boolean}}
   *   ratio < 1 表示比按量便宜；ready=false 时三个数都是 0
   */
  function analyze(priceFen, tokens) {
    const payg = paygPerMillionBilling();
    const yuan = (+priceFen || 0) / 100;
    const t = +tokens || 0;
    if (!payg || !yuan || !t) {
      return { ratio: 0, perMillion: 0, paygPerMillion: payg, ready: false };
    }
    const perMillion = yuan / (t / 1e6);
    return { ratio: perMillion / payg, perMillion: perMillion, paygPerMillion: payg, ready: true };
  }

  return {
    // 常量（产品决策，非价格）
    HIT: HIT, OUT_RATIO: OUT_RATIO, CACHE_DIV: CACHE_DIV, TIER_DISCOUNT: TIER_DISCOUNT,
    // 基准注入
    setBasis: setBasis, ready: ready, currentBasis: currentBasis, avgPrice: avgPrice,
    // 纯公式
    costPerMillionRaw: costPerMillionRaw,
    billingRatio: billingRatio,
    paygPerMillionBilling: paygPerMillionBilling,
    discountFor: discountFor,
    tokensForPrice: tokensForPrice,
    priceForTokens: priceForTokens,
    analyze: analyze,
  };
})();
