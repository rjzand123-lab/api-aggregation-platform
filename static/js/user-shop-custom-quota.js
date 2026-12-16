/* ============================================================
   用户端 · 额度包 TAB 的自定义额度包（user-shop-custom-quota.js）

   需求（2026-12-08 原话）：「按照每个档位的那种价格体系去新增一个自定义，
   就是可以选择自定义输入金额，然后购买对应 token 或者输入对应 token
   支付对应金额。你要记得初级、中级、高级、最高，它四个是有差别的哦。」

   四个额度包 TAB 各有一块自定义入口：公式相同、**档位倍率不同**。
   四档当前值全部由后端下发。

   本文件只管「一块表单长什么样、点了之后做什么」；换算公式在
   user-shop-custom-quota-calc.js（可单独跑测试，与后端逐字对齐）。

   ## 2026-12-08：不再显示「跨档 ×N」提示

   商品定价已撤销按买家档位加价（见 app/productprice.go），买包与账号
   档位无关。原来那条「你当前档位低于这一档，按 ×N 计价」的提示会误导：
   用户以为要多付，实际不收取。

   档位差异仍然存在，只是改由**档位倍率**表达：同样是 10 元，最高档给得
   比初级档少（高档系数更大）。这写在换算公式里，不需要额外提示。

   依赖：window.WalletCtx（money）、window.ShopQuota（额度文案）、
         window.ShopCustomQuotaCalc（换算）、window.ShopPayCreate（建单）
   ============================================================ */
'use strict';

window.UserShopCustomQuota = (() => {
  const W = window.WalletCtx;
  const Q = window.ShopQuota;
  const C = window.ShopCustomQuotaCalc;

  let ctx = null;    // 换算上下文（products_public 的 estimate 段）
  let curMask = 0;   // 当前 TAB 的档位掩码
  let mode = 'pay';  // pay = 按金额填，token = 按额度填
  // 版本（2026-12-08 需求方选 A：标准版 / 均衡版；2026-12-11 加谷价版）。
  //
  // 「自定义购买不应该和 token plan 包的计算方式一模一样嘛，只不过我们是
  // 选择输入了两个变量而已」——所以这里也要能选版本，与预设包同一条公式、
  // 同一组基准。默认标准版：它对应货架上的标准包，用户最先看到的就是它。
  // 值域与后端 CustomVersionValid 一致："100" / "50" / "0"。
  let version = '100';

  /** 掩码 → 中文名（与后端 app.TierMaskName 同一组字） */
  function maskName(mask) {
    return ({ 1: '初级', 2: '中级', 4: '高级', 8: '最高' })[+mask] || '初级';
  }

  /**
   * 后端上下文就绪（页面拿到 products_public 后调用一次）
   *
   * @returns {boolean} false 时整块不显示——宁可没有入口，也不要摆一个
   *   算不出数的空框（用户会以为坏了）。
   */
  function configure(est) {
    ctx = C ? C.context(est) : null;
    return !!ctx;
  }

  /** 整块 HTML（只在额度包 TAB 出现；未就绪返回空串） */
  function section(mask) {
    if (!ctx || !Q || !C) return '';
    curMask = +mask;
    if (C.tierIndex(curMask) < 0) return '';
    const f = C.crossFactor(ctx, curMask);
    // 跨档说明只在真的加价时出现：同级用户看到「×1」只会觉得啰嗦
    const cross = f > 1
      ? '<p class="sqc-cross">你当前档位低于这一档，按 <b>×' + f
        + '</b> 计价（与上面预设包同一套规则）</p>'
      : '';
    return '<div class="sqc" id="sqc">'
      + '<div class="sqc-head">'
      + '<div class="sqc-title">没找到想买的价格？</div>'
      + '<div class="sqc-sub">下面有预置的价位。想买别的金额，或想按 token 数量反推价格，直接在这里自己填。</div>'
      + '</div>'
      // 版本选择：与货架上的三个包一一对应，同样的钱选均衡版/谷价版就多拿。
      // 用按钮组而不是下拉：只有三个选项，下拉要多点一次才能看到。
      // 谷价版必须自带「仅谷时可用」提示——用户买了才发现白天用不了是
      // 最没法解释的一类客诉（见 user-shop-card.js versionTag 同因）。
      + '<div class="sqc-vers" role="group" aria-label="版本">'
      + '<button type="button" class="sqc-ver is-on" data-sqc-ver="100">标准版</button>'
      + '<button type="button" class="sqc-ver" data-sqc-ver="50">均衡版 · 额度更多</button>'
      + '<button type="button" class="sqc-ver" data-sqc-ver="0">谷价版 · 额度更多 · 仅谷时可用</button>'
      + '</div>'
      + cross
      + '<div class="sqc-modes" role="group" aria-label="换算方向">'
      + '<button type="button" class="sqc-mode is-on" data-sqc-mode="pay">按金额</button>'
      + '<button type="button" class="sqc-mode" data-sqc-mode="token">按额度</button>'
      + '</div>'
      + '<div class="sqc-row">'
      + '<label class="sqc-field">'
      + '<span class="sqc-affix" id="sqc-affix">¥</span>'
      + '<input id="sqc-input" type="text" inputmode="decimal" autocomplete="off"'
      + ' aria-label="金额或额度">'
      + '</label>'
      + '<button type="button" class="sqc-submit" id="sqc-submit">去支付</button>'
      + '</div>'
      + '<p class="sqc-hint" id="sqc-hint"></p>'
      + '</div>';
  }

  /** 千分位（额度是 9 位数，不分位读不出量级） */
  function group(n) {
    return Math.floor(n).toLocaleString('en-US');
  }

  /**
   * 按当前模式给出预览文案与下单参数
   *
   * @returns {{text?:string, payload?:object, err?:string}} err 为空串表示
   *   「还没填」，不是错误（用户刚打开就标红是不礼貌的）。
   */
  function evaluate(raw) {
    const s = String(raw == null ? '' : raw).trim();
    if (s === '') return { err: '' };
    if (mode === 'pay') {
      const fen = C.yuanToFen(s);
      if (!fen) return { err: '金额格式不正确（最多两位小数）' };
      if (fen < ctx.minFen) return { err: '单笔最低 ' + W.money(ctx.minFen / 100, 0) + ' 元' };
      if (fen > ctx.maxFen) return { err: '单笔最高 ' + W.money(ctx.maxFen / 100, 0) + ' 元' };
      const tokens = C.tokensOfPay(ctx, fen, curMask, version);
      if (!(tokens > 0)) return { err: '金额太小，换算不出额度' };
      return {
        text: '付 ' + W.money(fen / 100, 2) + ' 元，可得 <b>' + group(tokens) + '</b> token'
          + '（' + Q.quotaText(tokens) + '）',
        // payFen 一并带上：支付方式弹窗要显示「商品名 · ¥金额」，
        // 让用户在选扫码还是拉起 App 之前确认自己要付多少。
        payload: { amount: fen, payFen: fen, version: version },
      };
    }
    // 按额度：只接受纯整数（token 没有小数）
    if (!/^\d{1,12}$/.test(s)) return { err: '额度请填整数（单位 token）' };
    const tokens = parseInt(s, 10);
    if (!(tokens > 0)) return { err: '额度必须大于 0' };
    const pay = C.payOfTokens(ctx, tokens, curMask, version);
    if (!pay) return { err: '额度太小，换算不出金额' };
    if (pay < ctx.minFen) return { err: '折合金额低于 ' + W.money(ctx.minFen / 100, 0) + ' 元' };
    if (pay > ctx.maxFen) return { err: '折合金额超过 ' + W.money(ctx.maxFen / 100, 0) + ' 元' };
    // 回显正算额度而不是用户填的数：金额向上取整后实际会多给一点，
    // 页面写的必须是「真的会到账」的那个数。
    const got = C.tokensOfPay(ctx, pay, curMask, version);
    return {
      text: '付 ' + W.money(pay / 100, 2) + ' 元，可得 <b>' + group(got) + '</b> token'
        + '（' + Q.quotaText(got) + '）',
      payload: { tokens: tokens, payFen: pay, version: version },
    };
  }

  /**
   * 绑定（每次面板重绘都要重绑：DOM 已被替换）
   *
   * 事件逻辑在 user-shop-custom-quota-bind.js（2026-12-08 拆出：本文件到
   * 248 行超死线）。那边通过下面这组接口读本模块的状态，不直接碰模块变量
   * ——两个文件共享可变状态时，最容易出现的 bug 是「一边改了、另一边还按
   * 旧值算」，把读写收成显式接口能让这种错误变成编译期不通过。
   */
  function bind(onPaid) {
    if (!window.UserShopCustomQuotaBind) return;
    window.UserShopCustomQuotaBind.bind({
      getCtx: () => ctx,
      getMode: () => mode,
      setMode: v => { mode = v; },
      // getBalanced/setBalanced 语义保留给旧 bind 接口：新版改为
      // getVersion/setVersion，bind 文件两个都读，向后兼容。
      getBalanced: () => version === '50',
      setBalanced: v => { version = v ? '50' : '100'; },
      getVersion: () => version,
      setVersion: v => { version = v; },
      getMask: () => curMask,
      evaluate: evaluate,
      maskName: maskName,
      onPaid: onPaid,
    });
  }

  return { configure: configure, section: section, bind: bind };
})();
