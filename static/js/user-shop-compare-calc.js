/* ============================================================
   用户端 · 额度包对比计算（纯函数，无 DOM）

   三笔账必须使用**同一个命中/输出结构**：
     套餐：商品卡上的固定 token_limit，不随命中率变化；
     本站按量：售价 ÷ 该档位三项加权单价；
     官方：售价 ÷ 官方三项加权单价。

   为什么不能拿套餐单价直接和一个固定的「每百万 token 单价」比：
   套餐额度在卖出时已固定，而按量/官方的可购量随缓存命中率变化。
   命中率越高，缓存越便宜，同样的钱在按量/官方能买的 token 越多。
   因此本模块统一计算「同样一笔钱各自能买多少 token」。

   时间口径：
     全峰版：三方都按高峰价；
     均衡版：三方都按峰谷各半。
   它不是用户真实账单预测；真实谷时占比因人而异。
   ============================================================ */
'use strict';

window.ShopCompareCalc = (() => {
  /** 百分比输入转小数；非法返回 null，绝不把 NaN 带进结果 */
  function ratio(pct) {
    if (pct === null || pct === undefined || String(pct).trim() === '') return null;
    const n = Number(pct);
    return Number.isFinite(n) ? n / 100 : null;
  }

  /**
   * 三项加权单价。
   * @param {object} p 后端 ComparePriceSet
   * @param {number} hit 命中占全部 token 的比例（0~1）
   * @param {number} out 输出占全部 token 的比例（0~1）
   * @param {string} version "0" 谷价版（全谷价）/ "50" 均衡版（峰谷各半）/ 其余全峰
   */
  function weightedUnitPrice(p, hit, out, version) {
    if (!p) return 0;
    const miss = Math.max(0, 1 - hit - out);
    let input = +p.peak_input || 0;
    let cached = +p.peak_cached || 0;
    let output = +p.peak_output || 0;
    // 没配谷价的模型，峰谷同价；不能把缺失的 0 当成「谷时免费」。
    if (p.has_offpeak) {
      if (version === '0') {
        // 谷价版：整个包只能在谷时用，比价必须按**全谷价**口径，
        // 不能按峰谷各半——那会把谷价版成本低估一半，用户看到的
        // 「买包划算」是假的。
        input = +p.off_input || 0;
        cached = +p.off_cached || 0;
        output = +p.off_output || 0;
      } else if (version === '50') {
        input = (input + (+p.off_input || 0)) / 2;
        cached = (cached + (+p.off_cached || 0)) / 2;
        output = (output + (+p.off_output || 0)) / 2;
      }
    }
    const cross = +p.cross_factor > 0 ? +p.cross_factor : 1;
    return cross * (hit * cached + miss * input + out * output);
  }

  /**
   * 计算单个商品的对比结果。
   * @param {object} product 商品（pay_fen/price_fen/token_limit/compare）
   * @param {number} hitPct 命中率百分数，如 97
   * @param {number} outPct 输出率百分数，如 0.5
   * @returns {{error?:string}} 或完整结果
   */
  function calculate(product, hitPct, outPct) {
    const c = product && product.compare;
    if (!c || !c.payg || !c.official) return { error: '这个档位暂时没有可比的按量价格。' };
    const hit = ratio(hitPct);
    const out = ratio(outPct);
    if (hit === null || hit < 0 || hit > 1) return { error: '缓存命中率需填 0～100 之间的数字。' };
    if (out === null || out < 0 || out > (+c.max_out || 0.006)) {
      return { error: '输出占比需填 0～' + ((+c.max_out || 0.006) * 100).toFixed(1) + '% 之间的数字。' };
    }
    const miss = 1 - hit - out;
    if (miss < -1e-9) return { error: '命中率 + 输出率不能超过 100%，未命中率不能为负数。' };
    if (miss < 0) return { error: '命中率与输出率之和只能等于 100%。' };

    const priceFen = +product.pay_fen > 0 ? +product.pay_fen : (+product.price_fen || 0);
    const yuan = priceFen / 100;
    const qPack = +product.token_limit || 0;
    if (!(yuan > 0) || !(qPack > 0)) return { error: '商品价格或额度缺失，无法对比。' };

    const version = c.version === '50' ? '50' : (c.version === '0' ? '0' : '100');
    const paygUnit = weightedUnitPrice(c.payg, hit, out, version);
    const officialUnit = weightedUnitPrice(c.official, hit, out, version);
    if (!(paygUnit > 0) || !(officialUnit > 0)) return { error: '按量或官方价格为 0，无法对比。' };

    const qPayg = yuan / paygUnit * 1e6;
    const qOfficial = yuan / officialUnit * 1e6;
    const yourFactor = +c.payg.your_cross_factor > 0 ? +c.payg.your_cross_factor : 1;
    const yourPaygUnit = paygUnit * yourFactor;
    const qYourPayg = yuan / yourPaygUnit * 1e6;
    const packUnit = yuan / (qPack / 1e6);
    return {
      yuan, qPack, qPayg, qOfficial, paygUnit, officialUnit, packUnit,
      hit, out, miss, balanced: version === '50', valley: version === '0',
      yourFactor, yourPaygUnit, qYourPayg,
      tierPct: +c.payg.tier_pct > 0 ? +c.payg.tier_pct : 0,
      // 峰时可用上限：均衡包 = 总量 50%；谷价包 = 0（峰时完全不能用）；
      // 全峰包不适用。
      peakCap: version === '50' ? qPack / 2 : (version === '0' ? 0 : null),
      packGtPayg: qPack > qPayg,
      paygGtOfficial: qPayg > qOfficial,
      packGtOfficial: qPack > qOfficial,
      payg: c.payg, official: c.official, fx: +c.fx || 6.6721,
    };
  }

  return { calculate: calculate, unitPrice: weightedUnitPrice, ratio: ratio };
})();
