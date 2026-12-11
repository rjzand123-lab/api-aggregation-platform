/* ============================================================
   自定义额度包 · 纯换算（user-shop-custom-quota-calc.js）

   从 user-shop-custom-quota.js 拆出：那边加上表单与事件后 283 行，超
   240 死线。拆的依据是职责——本文件只回答「这个金额值多少 token」，
   不碰 DOM、不绑事件，因此可以单独跑测试（与后端 app/plan_custom.go
   逐字对齐的那几个数就是这么钉住的）。

   ## 公式（与 internal/app/plancustom.go 同源）

     额度 = 实付 ÷ 100 ÷ (基准单价 × 档位倍率) × 1e6

   反算：
     实付 = 额度 ÷ 1e6 × 基准单价 × 档位倍率 × 100（向上取整到分）

   ## 2026-12-08：不再有「跨档倍率」这一项

   商品定价已撤销按买家档位加价（见 app/productprice.go），谁买都是标价。
   旧公式是「基准价 = 实付 ÷ 跨档倍率」，那一步已经删掉——留着会算出
   与货架差 2~4 倍的额度。跨档加价改由**档位倍率**（当前值由后端下发）
   表达：档位越高，同样的钱给得越少。

   ## 为什么不用 PlanPricingQuota.tokensForPrice

   那个函数服务**后台建包**，结果向上取整到万位。用户自定义是「我付
   10 元，你得告诉我准确能拿多少」，凑整会让页面写 110,600,000、实际
   到账 110,595,001，用户核对只会认为少给了。公式相同、取整规则不同，
   是两个用途，不是两套口径。

   依赖：window.PlanPricing（基准单价与四档倍率，全部由后端下发）
   ============================================================ */
'use strict';

window.ShopCustomQuotaCalc = (() => {
  /** 四档掩码 → 档位序号（0..3），与后端 SingleTierOf 同源 */
  function tierIndex(mask) {
    switch (+mask) {
      case 1: return 0;
      case 2: return 1;
      case 4: return 2;
      case 8: return 3;
    }
    return -1;
  }

  /**
   * 一次渲染用到的换算上下文
   *
   * @param {object} est products_public 的 estimate 段（含 user_tier / cross_tier）
   * @returns {object|null} null = 换算依据没拿到，调用方应整块不显示
   */
  function context(est) {
    const P = window.PlanPricing;
    if (!est || !P || !P.ready()) return null;
    const base = P.planBaseUnit();
    const mult = {};
    [1, 2, 4, 8].forEach(m => { mult[m] = P.tierMultiplier(m); });
    if (!(base > 0) || !(mult[1] > 0)) return null;
    return {
      baseUnit: base,
      tierMult: mult,
      userTier: +est.user_tier || 0,
      crossTier: Array.isArray(est.cross_tier) ? est.cross_tier : [],
      minFen: +est.custom_min_fen || 100,
      maxFen: +est.custom_max_fen || 5000000,
    };
  }

  /**
   * 买这一档的跨档倍率 —— **恒为 1**（2026-12-08）
   *
   * 后端已撤销「按用户档位给商品加价」（见 app/productprice.go）。
   * 这里必须同步，否则会出现「页面按 ×2 折算、下单按原价」——
   * 用户看到的额度和实际到账差一倍，这是最难解释的一类客诉。
   *
   * 跨档加价没有消失，只是换到了**按量付费**那条路上（那里多付的钱
   * 换来的是真的调用了更贵的模型，成本确实更高）。买包是买商品，
   * 明码标价，谁买都是标价。
   *
   * 保留函数（而不是删掉调用点）是为了让 tokensOfPay / payOfTokens
   * 的算式与后端 CustomBaseFen / CustomPayFen 保持逐字对应，
   * 日后若要恢复按档定价，两边同时改一处即可。
   */
  function crossFactor(ctx, mask) {
    if (!ctx) return 0;
    return 1;
  }

  /**
   * 某档某版的标定基准（与 app.PlanBaseUnitByVersion 同源）
   *
   * @param {object}  ctx     换算上下文
   * @param {number}  mask    档位掩码
   * @param {string}  version 版本标记："0" 谷价版 / "50" 均衡版 / 其余全峰版
   * @returns {number} 0 = 拿不到基准，调用方必须降级（不显示、不下单）
   *
   * 三个数全部由后端下发（PlanPricing.planBaseUnitFor），前端不做比例
   * 换算——反推的数值后端一调价就悄悄错，而错的表现是「页面显示 A、
   * 实际到账 B」。
   *
   * ## 为什么改成三态（2026-12-11）
   *
   * 旧签名是 boolean balanced：true 均衡版、false 标准版。谷价版进来后
   * boolean 装不下三个版本。参数名改 version 传字符串，旧调用点传
   * false/true 仍能工作：!!false = "false" ≠ "0" ≠ "50" → 走全峰版，
   * "true" 同理。向后兼容靠参数解读而不是另造新函数。
   */
  function baseOf(ctx, mask, version) {
    const P = window.PlanPricing;
    if (!P || !P.planBaseUnitFor) return ctx ? ctx.baseUnit : 0;
    const v = P.planBaseUnitFor(mask, version);
    return v > 0 ? v : 0;
  }

  /**
   * 实付(分) → 额度（与 app.CustomTokensForPay 逐字一致，含 ROUND）
   *
   * @param {object}  ctx      换算上下文
   * @param {number}  payFen   实付（分）
   * @param {number}  mask     档位掩码
   * @param {string}  version  版本标记（默认全峰版；兼容旧的 boolean 入参）
   */
  function tokensOfPay(ctx, payFen, mask, version) {
    if (!ctx) return 0;
    const f = crossFactor(ctx, mask);
    const m = ctx.tierMult[+mask];
    const base = baseOf(ctx, mask, version);
    if (!(f > 0) || !(m > 0) || !(base > 0)) return 0;
    const baseFen = Math.round(payFen / f);
    if (baseFen <= 0) return 0;
    return Math.round(baseFen / 100 / (base * m) * 1e6);
  }

  /**
   * 额度 → 实付(分)（与 app.CustomPayForTokens 逐字一致）
   *
   * 反算是两次取整（先四舍五入到分、再乘跨档向上取整），两次都可能把
   * 金额压到「正算回来不够用户要的那个数」。实测要 10,000,001 token 时
   * 反算 90 分、正算只有 9,953,550——少了 0.5%。
   *
   * 用户指定的额度不能少给，所以逐步加 1 分直到正算够数。后端有同一段
   * 补偿（plan_custom.go），两边必须一致，否则页面显示 90 分、下单扣 91 分。
   */
  function payOfTokens(ctx, tokens, mask, version) {
    if (!ctx) return 0;
    const f = crossFactor(ctx, mask);
    const m = ctx.tierMult[+mask];
    const base = baseOf(ctx, mask, version);
    if (!(f > 0) || !(m > 0) || !(base > 0) || !(tokens > 0)) return 0;
    const baseFen = Math.round(tokens / 1e6 * base * m * 100);
    if (baseFen <= 0) return 0;
    let pay = Math.ceil(baseFen * f);
    // 上限 1000 次只是防御性护栏（正常 1~2 次即满足）：
    // 真跑满说明公式坏了，返回 0 让调用方显示错误，绝不返回一个错的价。
    for (let i = 0; i < 1000; i++) {
      if (tokensOfPay(ctx, pay, mask, version) >= tokens) return pay;
      pay++;
    }
    return 0;
  }

  /** 元字符串 → 整数分（字符串切分，不用 parseFloat * 100） */
  function yuanToFen(raw) {
    const s = String(raw == null ? '' : raw).trim();
    const m = /^(\d{1,9})(?:\.(\d{1,2}))?$/.exec(s);
    if (!m) return 0;
    const cents = m[2] ? parseInt((m[2] + '0').slice(0, 2), 10) : 0;
    return parseInt(m[1], 10) * 100 + cents;
  }

  return {
    tierIndex: tierIndex,
    context: context,
    crossFactor: crossFactor,
    tokensOfPay: tokensOfPay,
    payOfTokens: payOfTokens,
    yuanToFen: yuanToFen,
  };
})();
