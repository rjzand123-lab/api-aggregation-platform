/* ============================================================
   用户端 · 额度包「买包 vs 按量付费」对照表（user-shop-plan-table.js）

   ## 2026-12-08 合并了原来的对照图

   此前页面上有**两块讲同一件事**的内容：

     · 本文件（表格）：同样的钱，买包 vs 按量，哪个量多
     · user-shop-plan-chart.js（条形图）：同样的钱，买包 vs 官方全峰价

   两者算的是同一个比值，只是呈现方式不同（表格 / 条形）。
   用户要滑两次才看到同一个结论，而且两块的基准还略有出入
   （一个用站内按量价、一个用官方峰价），容易让人以为数据打架。

   现在合成一块：**表格给全部价位**（一次看全 6 个价位），
   **每行带一条比例条**（一眼看出长短）。chart 模块已删除。

   ## 两个数为什么可比

   两边都是「token 总数」，同一量纲：

     买包 → token_limit（2026-12-07 起就是 token 总数，缓存不打折）
     按量 → 同样的钱 ÷ 按量峰价

   总数口径是「输入（含缓存命中）+ 输出」（见 internal/app/billing_tokens.go
   的 PlanTokens），与包内额度完全同源，所以可以直接相除。

   ## 为什么用站内按量价而不是官方价

   用户实际要付的是**站内的按量价**（price_rules，已是官方 ×0.8）。
   拿官方原价比，包会显得更划算，但那个"便宜"他永远拿不到——
   他能选的只有「买包」和「在站内按量付」，对照必须在他能选的两者之间做。

   依赖：window.WalletCtx（T）、window.PlanPricing
   ============================================================ */
'use strict';

window.ShopPlanTable = (() => {
  const { T } = window.WalletCtx;
  const P = window.PlanPricing;

  /** 金额格式化（分 → 元） */
  function yuan(fen) {
    return (Math.round(+fen || 0) / 100).toFixed(2);
  }

  /** 数字千分位 */
  function num(n) {
    return Math.round(n).toLocaleString('en-US');
  }

  /** 量级 + 原数：上亿的数字只写量级没法对账，带上括号里的原数 */
  function big(n) {
    const v = Math.round(+n || 0);
    const exact = v.toLocaleString('en-US');
    if (v >= 1e8) return (v / 1e8).toFixed(2) + ' 亿';
    if (v >= 1e4) return (v / 1e4).toFixed(0) + ' 万';
    return exact;
  }

  /**
   * 单个商品「买包 vs 按量」的对照数据
   *
   * @param {object} p 商品（需 price_fen / pay_fen / token_limit / tier_mask）
   * @returns {object|null} 缺价或缺额度时返回 null（不编数字）
   */
  function compare(p) {
    // ## 用实付价（pay_fen），不是标价
    //
    // 2026-12-08 起商品不再按买家档位加价，两者实际相等；但保留这个
    // 取值顺序是为了兼容：一旦将来恢复按档定价，卡片与表格会同时跟上，
    // 不会出现「卡片 ¥19.60、表里 ¥9.80」这种两处口径不一致。
    const priceFen = +p.pay_fen > 0 ? +p.pay_fen : (+p.price_fen || 0);
    // ## token_limit 自 2026-12-07 起就是**token 总数**（单一合计池口径）
    //
    // 历史坑（两次）：① 最初把原始 token 直接除以计费单价，量纲不同，
    // 最高包被算成「少 50% 的量」；② 修完①后又乘了一次 billingRatio，
    // 那时 token_limit 是计费 token，等于重复折算，1652 万被算成 269 万。
    // 现在 token_limit 就是原始 token 数（billingRatio 恒为 1），
    // **直接用，不再折算**。
    const billTokens = +p.token_limit || 0;
    // ## 按量基准必须按**该商品所在档位**取（2026-12-08 修）
    //
    // 旧实现用 P.paygPerMillionPeak()——那是**基准模型**（deepseek-flash）
    // 的峰价，与商品档位无关。于是高级包、最高包都被拿去和一个不属于
    // 它们档位的单价对比，算出的「多 X%」是错的。
    //
    // 现在优先用后端逐商品下发的 payg_unit_price（按商品档位算好），
    // 缺失时才退回基准价。后端那个数才是「这个包对应档位的按量价」。
    const payg = +p.payg_unit_price > 0
      ? +p.payg_unit_price
      : (P ? P.paygPerMillionPeak() : 0);
    if (!priceFen || !billTokens || !(payg > 0)) return null;
    const paygTokens = (priceFen / 100) / payg * 1e6;
    return {
      priceFen: priceFen,
      billTokens: billTokens,
      paygTokens: paygTokens,
      paygUnit: payg,
      unit: priceFen / 100 / (billTokens / 1e6),
      diff: billTokens / paygTokens - 1
    };
  }

  /** 一行里的比例条：包占满，按量按比例缩短 */
  function bar(c) {
    const pct = Math.max(2, Math.min(100, Math.round(c.paygTokens / c.billTokens * 100)));
    return '<div class="pn-bars">'
      + '<div class="pn-bar pn-bar-plan" style="width:100%">'
      + '<span class="pn-bar-lbl">买包</span>'
      + '<span class="pn-bar-val">' + big(c.billTokens) + '</span>'
      + '</div>'
      + '<div class="pn-bar pn-bar-payg" style="width:' + pct + '%">'
      + '<span class="pn-bar-lbl">按量</span>'
      + '<span class="pn-bar-val">' + big(c.paygTokens) + '</span>'
      + '</div>'
      + '</div>';
  }

  /**
   * 对照表 HTML（无可用商品时返回空串）
   *
   * @param {Array} items 商品列表（只取额度包，即带 token_limit 的）
   */
  function tableHTML(items) {
    const rows = (items || []).map(p => {
      const c = compare(p);
      if (!c) return '';
      // ## 2026-12-08：统一说「省多少」，不再说「多多少」
      //
      // 「便宜 45%」与「多拿 82%」是同一件事的两种说法（数量比 = 1/单价比），
      // 两个数都对，但**卡片上写的是「比按量省 45%」**（后端 save_percent）。
      // 表格若同时写「多 82%」，用户看到同一张卡两个数不一致，只会认为
      // 有一处算错了——而解释「这其实是同一件事」的成本远高于统一口径。
      //
      // 所以这里也用单价比：省 = 1 - 包单价 ÷ 按量单价。
      // 与后端卡片同为「向零取整」：4.9% 显示 4%，不能这里四舍五入成 5%。
      const rawSave = (1 - c.unit / c.paygUnit) * 100;
      const save = rawSave >= 0 ? Math.floor(rawSave) : Math.ceil(rawSave);
      const tag = save >= 0
        ? '<span class="pn-badge pn-good">省 ' + save + '%</span>'
        : '<span class="pn-badge pn-warn">贵 ' + Math.abs(save) + '%</span>';
      return '<tr>'
        + '<td>' + T(p.name) + '</td>'
        + '<td class="pn-num">¥' + yuan(c.priceFen) + '</td>'
        + '<td class="pn-num">' + num(c.billTokens) + '</td>'
        + '<td class="pn-num">¥' + c.unit.toFixed(4) + '</td>'
        + '<td class="pn-num">' + num(c.paygTokens) + '</td>'
        + '<td class="pn-num">' + tag + '</td>'
        + '<td class="pn-bar-cell">' + bar(c) + '</td>'
        + '</tr>';
    }).filter(Boolean);
    if (!rows.length) return '';
    // ## 2026-12-11 手机端溢出修复：表格外面套一层滚动容器
    //
    // 7 列在手机上放不下，此前是把「横向滚动」直接加在 <table> 上并给它
    // min-width:720px——元素自己被撑到 720px，就没有可滚动的余量，
    // 结果是**撑出卡片**、整页能左右拖，而不是表格内部滑动。
    //
    // 现在滚动交给外层 .pn-scroll：它宽度跟随卡片，内部表格才允许更宽。
    // 桌面上这层容器不产生任何视觉差异（表格本来就在卡片内）。
    return '<div class="pn-scroll">'
      + '<table class="pn-table pn-table-wide">'
      + '<thead><tr>'
      + '<th>额度包</th>'
      + '<th class="pn-num">售价</th>'
      + '<th class="pn-num">包内额度</th>'
      + '<th class="pn-num">折合单价<br><span class="pn-th-sub">元/百万 token</span></th>'
      + '<th class="pn-num">同样的钱<br>按量能跑</th>'
      + '<th class="pn-num">省多少</th>'
      + '<th>长度对比</th>'
      + '</tr></thead>'
      + '<tbody>' + rows.join('') + '</tbody>'
      + '</table>'
      + '</div>'
      + '<p class="pn-dim">两边都是 token 总数——同一个池子里扣的那个数，'
      + '输入（含缓存命中）与输出都按实际 token 全额计，同量纲才可比。'
      + '按量一侧用<b>本站按量价</b>（不是官方原价）：你实际能选的只有'
      + '「买包」和「在本站按量付」，对照就在这两者之间做。'
      + '本站按量价已含档位差异，包与它同档对比才公平。'
      + '本表统一按 <b>95% 缓存命中、4.4% 未命中、0.6% 输出</b>计算；'
      + '全峰版按高峰价，均衡版按峰谷各半，谷价版按全谷价（高峰时段不可用）。'
      + '点商品卡上的「对比」可以自己改命中率。</p>'
      + '<p class="pn-dim">「省 X%」= 同样的 token 数，买包比按量付少花 X%。'
      + '档位越高省得越少——因为高档包的单价更接近按量价，'
      + '它卖的是更好的渠道和更宽的限速，不是更便宜的量。</p>';
  }

  return { tableHTML: tableHTML, compare: compare, yuan: yuan, num: num, big: big };
})();
