/* ============================================================
   额度包定价换算器（plan-pricing.js）

   ## 豁免：239 行（200 目标线之上，240 死线之下）。原因：本文件是「按后端下发基准价做按量成本折算」这一条公式链，setBasis 注入基准、ready/currentBasis/avgPrice 读同一份状态、missShare/costPerMillionRaw/billingRatio/paygPerMillionBilling 四个公式必须按同一份 basis 解释；拆开就要把 basis、price、PEAK_SHARE_FALLBACK 三个私有状态与「命中+未命中+输出=100%」的口径一起当参数传，反而看不出它们算的是同一件事。额度标定（售价↔token）此前已拆到 plan-pricing-quota.js，那次拆走的正是可独立成篇的第二个业务。
   已确认无重复代码：check-duplicates.sh 对本文件报的两条均非真重复——`blend` 是测试为独立验算按同式重写（刻意不调实现），`analyze` 是转发到 quota 模块的一行壳，实现都只有一份。
   已确认职责单一、无法再按子流程拆：剩下的每个函数都是同一条公式链上的一步，单独拆出去没有第二个调用点，只会多一层跳转。

   后台建额度包时用：填售价 → 自动算出该给多少 token（或反过来）。

   ## 为什么单独一个文件

   这套换算前端（admin-products-plan-calc）与用户端说明卡
   （user-shop-plan-note）都要用，公式必须只有一份。两份实现迟早漂移，
   而漂移的后果是「后台按 A 算、用户看到 B 算」，对账时无从解释。

   ## 价格从哪来（2026-12-06 改造）

   本文件**不再持有任何价格常量**。

   旧实现把 Flash 峰谷价写死成 PEAK = {1.6, 6.4, 0.032} / OFF = {0.8, 3.2, 0.016}。
   2026-12-06 price_rules 改成八折（1.28/5.12/0.0256）后这里没跟着改，
   同一套公式算出两个数（0.8593 vs 0.7448 元/百万），漂移 15.4%，
   后台按旧价标定的 token_limit 比应有值少 13.3%。
   根因不是「常量写错了」，而是**价格被写在前端**——所以把价格移回后端。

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
  // 兜底默认值：后端 plan_pricing 下发时会被覆盖。必须与 internal/app 的
  // planEstimateCacheHit(0.92) / planEstimateOutputRatio(0.01) 保持一致，
  // 否则「后端挂了走兜底」时算出的按量单价是旧口径（曾写成 0.90/0.0055）。
  // 2026-12-07：命中 93% → 92%（漏改只在后端挂掉时暴露，平时看不出来）。
  const HIT = 0.92;
  const OUT_RATIO = 0.01;
  // 缓存命中不打折（2026-12-07）：额度就是 token 总数，缓存命中全量计入。
  // 这个兜底值必须与后端 tokenPlanCacheDivisor 一致，否则后端挂了走兜底时
  // 前端算出的按量单价会小 6 倍（历史上它就是 10，正是那个口径）。
  const CACHE_DIV = 1;

  // 峰时占比兜底：由后端算好下发（billingPeakHours 实算 = 20.83%）。
  // 拿不到时给 0 —— 即「全按谷价算」，那是最低可能的挂牌价，方向安全。
  const PEAK_SHARE_FALLBACK = 0;

  /**
   * 包倍率完全由后端下发（?route=plan_pricing 的 tier_multiplier）。
   *
   * 不在前端写死的原因：倍率是产品定价决策，与峰谷价一样属于「改一次
   * 就要全线同步」的参数。写死在前端，改价后后台换算器会按旧倍率算出
   * 与货架不一致的额度——这正是 plan-pricing.js 历史上出现过的问题
   * （Flash 峰谷价写死导致漂移 15.4%）。
   *
   * 未下发时 tokensForPrice 返回 0，调用方显示「换算依据未加载」，
   * 而不是拿一个猜测的倍率算出一个看起来正常、实际错误的数字。
   */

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
      // 额度标定基准（元/百万原始 token）与四档包倍率（2026-12-06）
      baseUnit: Number.isFinite(+b.plan_base_unit) && +b.plan_base_unit > 0
        ? +b.plan_base_unit : 0,
      // 均衡版的两档基准（2026-12-08）：同一价位有两个包，标定基准不同。
      // 由后端下发而不是前端按比例算——比例反推的数值后端一调价就悄悄错，
      // 而错的表现是「页面写的 B 与卡片上的额度对不上」。
      baseUnitBalanced: Number.isFinite(+b.plan_base_unit_balanced) && +b.plan_base_unit_balanced > 0
        ? +b.plan_base_unit_balanced : 0,
      baseUnitBalancedLite: Number.isFinite(+b.plan_base_unit_balanced_lite) && +b.plan_base_unit_balanced_lite > 0
        ? +b.plan_base_unit_balanced_lite : 0,
      tierMult: b.tier_multiplier && typeof b.tier_multiplier === 'object'
        ? b.tier_multiplier : null,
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

  /**
   * 未命中占比 = 1 - 命中 - 输出
   *
   * ## 为什么必须这样算（2026-12-06 修正）
   *
   * 旧写法用 (1 - hit) 当未命中，把「输出」那一份又算进了未命中里——
   * 三项占比之和变成 100% + outRatio，成本虚高。输出占比 0.55% 时误差
   * 只有 0.5%，看不出来；现在输出占比 1%，误差 1%，在百万级 token 上
   * 就是 1 万个 token 的偏差，不能再忽略。
   *
   * 三项互斥：命中 + 未命中 + 输出 = 100%。
   */
  function missShare() {
    if (!basis) return 0;
    const m = 1 - basis.hit - basis.outRatio;
    return m > 0 ? m : 0;
  }

  /** 每百万原始 token 的成本（元）；未就绪返回 0 */
  function costPerMillionRaw() {
    if (!price || !basis) return 0;
    return missShare() * price.input
      + basis.hit * price.cache
      + basis.outRatio * price.output;
  }

  /**
   * 每 1 个原始 token 折成多少额度 token
   *
   * 2026-12-07 定稿后 cacheDiv = 1，所以它恒等于 1（三项占比之和）。
   * 保留这条式子而不是直接 return 1：前端与后端用同一个 cache_divisor
   * 契约，将来若再引入折算，改的是下发值而不是公式。
   */
  function billingRatio() {
    if (!basis) return 0;
    return missShare() + basis.outRatio + basis.hit / basis.cacheDiv;
  }

  /** 按量付费折合「每百万 token」多少钱（元，峰谷加权）；未就绪返回 0 */
  function paygPerMillionBilling() {
    const br = billingRatio();
    if (br <= 0) return 0;
    return costPerMillionRaw() / br;
  }

  /** 按量付费折合「每百万 token」多少钱（**全峰价**）；实现见 plan-pricing-quota.js */
  function paygPerMillionPeak() {
    return quota().paygPerMillionPeak(basis);
  }

  // 额度标定（售价 ↔ token）实现在 plan-pricing-quota.js：本文件只做
  // 按量成本折算，加入标定后超 240 行死线。保留同名转发不改调用方。
  /** 额度模块未加载时的降级实现：一律返回 0，调用方显示「换算依据未加载」 */
  const NO_QUOTA = {
    tokensForPrice: () => 0, priceForTokens: () => 0,
    planBaseUnit: () => 0, tierMultiplier: () => 0, paygPerMillionPeak: () => 0,
    analyze: () => ({ ratio: 0, perMillion: 0, paygPerMillion: 0, ready: false })
  };
  let quotaMod = null;
  function quota() {
    if (!quotaMod && window.PlanPricingQuota) {
      quotaMod = window.PlanPricingQuota;
      quotaMod.bind(function () { return basis; });
    }
    return quotaMod || NO_QUOTA;
  }
  const tokensForPrice = (p, m) => quota().tokensForPrice(p, m);
  const priceForTokens = (t, m) => quota().priceForTokens(t, m);
  const planBaseUnit = () => quota().planBaseUnit();
  /** 按档位与版本取标定基准（2026-12-08 两版包） */
  const planBaseUnitFor = (mask, balanced) => quota().planBaseUnitFor(mask, balanced);
  const tierMultiplier = (m) => quota().tierMultiplier(m);

  /** 售价 + token 相当于按量付费的多少（实现在 quota 模块，语义见那边） */
  function analyze(priceFen, tokens) {
    return quota().analyze(priceFen, tokens, paygPerMillionBilling());
  }

  return {
    // 常量（产品决策，非价格）
    HIT: HIT, OUT_RATIO: OUT_RATIO, CACHE_DIV: CACHE_DIV,
    // 基准注入
    setBasis: setBasis, ready: ready, currentBasis: currentBasis, avgPrice: avgPrice,
    // 纯公式
    costPerMillionRaw: costPerMillionRaw,
    billingRatio: billingRatio,
    paygPerMillionBilling: paygPerMillionBilling,
    paygPerMillionPeak: paygPerMillionPeak,
    planBaseUnit: planBaseUnit,
    planBaseUnitFor: planBaseUnitFor,
    tierMultiplier: tierMultiplier,
    tokensForPrice: tokensForPrice,
    priceForTokens: priceForTokens,
    analyze: analyze,
  };
})();
