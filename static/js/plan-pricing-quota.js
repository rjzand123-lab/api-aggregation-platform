/* ============================================================
   plan-pricing-quota.js —— 额度标定（售价 ↔ token 双向换算）

   ## 为什么单独一个文件

   plan-pricing.js 原本只做「按量付费成本折算」（峰谷价、命中率、计费比），
   加入额度标定后超过 240 行死线。两者职责不同：
     · plan-pricing.js      回答「这个价在按量计费下值多少」
     · plan-pricing-quota.js 回答「这个包该给多少 token」
   放一起会让改包价的人误改峰谷折算，反之亦然。

   ## 标定模型（2026-12-06 重定）

   旧：额度 = 售价 ÷ (按量价 × 档位折扣 0.7/0.6)
   新：额度 = 售价 ÷ (PlanBaseUnit × 包倍率)

   PlanBaseUnit 是**上游成本**（官方峰价加权 0.1518 元/百万原始 token），
   不是按量售价。旧模型下包价跟随按量价，新模型下跟随成本——两种模型
   算出的额度必然不同，旧模型与既有 24 个包偏差 62%~74%。

   基准与倍率**全部由后端下发**（?route=plan_pricing），前端不写死：
   倍率是产品定价决策，写死会让改价后后台换算器与货架不一致。
   ============================================================ */
'use strict';

window.PlanPricingQuota = (() => {
  /**
   * 读取基准（由 plan-pricing.js 的 setBasis 注入后传入）
   *
   * 用函数注入而不是各自持有状态：两个模块各存一份基准，必然出现
   * 「plan-pricing 已更新、quota 还是旧的」这种半更新状态。
   */
  let getBasis = function () { return null; };

  function bind(getter) {
    getBasis = getter;
  }

  /** 额度标定基准（元/百万原始 token），由后端下发；未就绪返回 0 */
  function planBaseUnit() {
    const b = getBasis();
    return b && Number.isFinite(+b.baseUnit) ? +b.baseUnit : 0;
  }

  /**
   * 某档位的标定基准（元/百万原始 token）
   *
   * @param {number} tierMask 档位掩码（1/2/4/8）
   * @param {string} version  版本标记："0" 谷价版 / "50" 均衡版 / 其余全峰版
   * @returns {number} 未下发返回 0（调用方须降级，不得猜测）
   *
   * 均衡版在初级/中级用 lite 基准（只多给 15%，免费池容量有限），
   * 在高级/最高用标准均衡基准（多给 23%）。谷价版四档统一（谷价本身
   * 就是同一套峰谷表推出来的，没有「初级池子小所以要少给」的问题）。
   * 全部由后端下发，这里只做选择，不参与任何比例换算。
   */
  function planBaseUnitFor(tierMask, version) {
    const b = getBasis();
    if (!b) return 0;
    // 兼容旧的 boolean 入参（2026-12-11）：谷价版进来前签名是
    // `balanced:boolean`，仓里仍有测试与旧调用点传 true/false。
    // String(true) === 'true' 既不等于 '50' 也不等于 '0'，若不显式
    // 归一，所有旧调用会被静默当成标准版——表现为「传了 true 却按
    // 标准版算」，数值差 30%，且不报错。
    // 归一方向：true → '50'（均衡版），false → '100'（标准版）。
    if (version === true) version = '50';
    else if (version === false || version == null) version = '100';
    if (String(version) === '0') {
      return Number.isFinite(+b.baseUnitValley) && +b.baseUnitValley > 0
        ? +b.baseUnitValley : 0;
    }
    if (String(version) === '50') {
      const lite = +tierMask === 1 || +tierMask === 2;
      const v = lite ? b.baseUnitBalancedLite : b.baseUnitBalanced;
      return Number.isFinite(+v) && +v > 0 ? +v : 0;
    }
    return Number.isFinite(+b.baseUnit) && +b.baseUnit > 0 ? +b.baseUnit : 0;
  }

  /** 某档位的包倍率，由后端下发；未下发返回 0（调用方须降级，不得猜测） */
  function tierMultiplier(tierMask) {
    const b = getBasis();
    if (b && b.tierMult && Number.isFinite(+b.tierMult[+tierMask])) {
      return +b.tierMult[+tierMask];
    }
    return 0;
  }

  /**
   * 售价 → 应给多少 token（原始 token）
   *
   * @param {number} priceFen  售价（分）
   * @param {number} tierMask  解锁档位掩码（1/2/4/8）
   * @returns {number} token 数（向上取整到万位）；基准未就绪返回 0
   *
   * 向上取整而不是四舍五入：多给一点对用户有利，少给会让人发现
   * 「按你的公式算出来是 1630 万，怎么只给了 1629 万」。
   *
   * 公式与 scripts/plan-calc.py、后端 PlanTokensForPrice 完全同源。
   */
  function tokensForPrice(priceFen, tierMask) {
    const base = planBaseUnit();
    const mult = tierMultiplier(tierMask);
    if (base <= 0 || mult <= 0) return 0;
    const yuan = (+priceFen || 0) / 100;
    if (yuan <= 0) return 0;
    return Math.ceil(yuan / (base * mult) * 1e6 / 10000) * 10000;
  }

  /**
   * token → 建议售价（元）
   *
   * 与 tokensForPrice 互为逆运算，必须用同一套基准：若一个用「按量价×折扣」
   * 另一个用「成本基准×倍率」，后台点「按 token 填售价」再点「按售价填 token」
   * 会得到两个不同的数。
   *
   * @returns {number} 元（保留两位小数）；基准未就绪返回 0
   */
  function priceForTokens(tokens, tierMask) {
    const base = planBaseUnit();
    const mult = tierMultiplier(tierMask);
    if (base <= 0 || mult <= 0) return 0;
    const t = +tokens || 0;
    if (t <= 0) return 0;
    return Math.round(t / 1e6 * base * mult * 100) / 100;
  }

  /**
   * 售价 + token 组合相当于按量付费的多少倍
   *
   * 从 plan-pricing.js 移来（该文件已到 240 行死线）。语义不变：
   * ratio < 1 表示比按量便宜；ready=false 时三个数都是 0。
   */
  function analyze(priceFen, tokens, paygPerMillion) {
    const yuan = (+priceFen || 0) / 100;
    const t = +tokens || 0;
    const payg = +paygPerMillion || 0;
    if (!payg || !yuan || !t) {
      return { ratio: 0, perMillion: 0, paygPerMillion: payg, ready: false };
    }
    const perMillion = yuan / (t / 1e6);
    return { ratio: perMillion / payg, perMillion: perMillion, paygPerMillion: payg, ready: true };
  }

  /**
   * 按量付费折合「每百万 token」多少钱（**全峰价**）
   *
   * ## 为什么对比要用峰价（2026-12-07）
   *
   * 包覆盖的是**全时段**使用，用户在高峰期跑也算在包里。而加权价
   * （峰时仅占约 20.8%）会把包显得「比按量贵」——那不是同一件事。
   * 用峰价对比才公平：包把最贵时段的成本也锁住了。
   */
  function paygPerMillionPeak(basis) {
    if (!basis || !basis.peak) return 0;
    const m = missShare(basis);
    const br = m + basis.outRatio + basis.hit / basis.cacheDiv;
    if (br <= 0) return 0;
    const raw = m * basis.peak.input
      + basis.hit * basis.peak.cached
      + basis.outRatio * basis.peak.output;
    return raw / br;
  }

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
  function missShare(basis) {
    if (!basis) return 0;
    const m = 1 - basis.hit - basis.outRatio;
    return m > 0 ? m : 0;
  }

  /**
   * 每百万原始 token 的成本（元）；basis/price 未就绪返回 0
   *
   * 2026-12-11 从 plan-pricing.js 移来（那边 254 行超死线）。本文件
   * 不持有状态，纯函数显式传 basis/price（都由 plan-pricing.js 的
   * setBasis 构造）：三个公式必须按**同一份** basis 解释，参数显式化
   * 是为了让「既然只读一份快照」这件事一眼可见。
   */
  function costPerMillionRaw(basis, price) {
    if (!price || !basis) return 0;
    return missShare(basis) * price.input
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
  function billingRatio(basis) {
    if (!basis) return 0;
    return missShare(basis) + basis.outRatio + basis.hit / basis.cacheDiv;
  }

  /** 按量付费折合「每百万 token」多少钱（元，峰谷加权）；未就绪返回 0 */
  function paygPerMillionBilling(basis, price) {
    const br = billingRatio(basis);
    if (br <= 0) return 0;
    return costPerMillionRaw(basis, price) / br;
  }

  return {
    bind: bind,
    planBaseUnit: planBaseUnit,
    planBaseUnitFor: planBaseUnitFor,
    tierMultiplier: tierMultiplier,
    tokensForPrice: tokensForPrice,
    priceForTokens: priceForTokens,
    analyze: analyze,
    paygPerMillionPeak: paygPerMillionPeak,
    missShare: missShare,
    costPerMillionRaw: costPerMillionRaw,
    billingRatio: billingRatio,
    paygPerMillionBilling: paygPerMillionBilling
  };
})();
