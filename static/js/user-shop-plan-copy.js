/* ============================================================
   额度包 · 「复制这段话去问 AI」的验算文本（user-shop-plan-copy.js）

   从 user-shop-plan-vars.js 拆出（2026-12-08）：那边 254 行，超 240 死线。
   拆的依据是职责——本文件只负责「把变量拼成一段人话」和「把这段人话
   放进剪贴板」，不碰表格结构。两者都能单独跑测试（拼文本不依赖 DOM）。

   ## 这段文本存在的理由（需求方原话）

   「把每个数据是多少，为什么是这个数据放到购买页面啊……最好告知变量是
     谁，让别人不懂的可以直接复制问ai，通过改变变量询问是否正确」

   所以文本必须做到三件事：
     1. 列出每个变量的**当前值**和**它是什么**（不能只给字母）
     2. 给出**两条公式**，让人能把数代进去
     3. 末尾留一个**对照提问**（换一个变量再算一次），
        这样 AI 的回答可以被用来验证「公式理解对不对」，
        而不只是验证「这一次算得对不对」

   ## 为什么不把文本放在 DOM 的 data 属性里现拼

   原先就是那么做的（data-text）。缺点：用户复制后改了商品再复制，
   拿到的是旧文本；而且属性里的换行会被 HTML 规范折叠。现在由本模块
   持有变量快照，每次点击现拼。

   依赖：window.ShopPlanVars 提供变量快照（见那边的 collect）
   ============================================================ */
'use strict';

window.ShopPlanCopy = (() => {
  /** 千分位（额度是 9 位数，不分位读不出量级） */
  function num(n) {
    return Math.round(+n || 0).toLocaleString('en-US');
  }

  /** 档位掩码 → 中文名（与后端 TierMaskName 同一组字） */
  function tierName(mask) {
    return ({ 1: '初级', 2: '中级', 4: '高级', 8: '最高' })[+mask] || '初级';
  }

  /**
   * 拼出可复制的验算文本
   *
   * @param {object} v     变量快照（A/D/B/C/tok/pay/mask/hit/miss/out/pIn/pOut/pCache）
   * @param {string} pname 商品名（已转义）
   * @returns {string} 一整段人话，用户丢给任何 AI 都能验算
   */
  function text(v, pname) {
    if (!v) return '';
    // ## 2026-12-08 删掉「D 跨档倍数」与「实付 = A × D」
    //
    // 商品不再按买家档位加价，D 恒为 1。留着它会有两个后果：
    //   ① 用户拿这段去问 AI，AI 会指出「实付 = A × D 与实付 = A 矛盾」；
    //   ② 这段文本的全部意义是让用户自己验算，公式自相矛盾等于自毁。
    return '请帮我核对这个额度包的计算是否正确，并逐步列出算式。\n\n'
      + '商品：' + pname + '\n\n'
      + '已知变量：\n'
      + '  A 标价 = ' + v.A.toFixed(2) + ' 元（后台填的商品价，所有人买都是这个价）\n'
      + '  B 基准单价 = ' + v.B.toFixed(5) + ' 元/百万 token（平台进货价，'
      + '= ' + (v.hit * 100).toFixed(0) + '%×' + v.pCache.toFixed(5)
      + ' + ' + (v.miss * 100).toFixed(0) + '%×' + v.pIn.toFixed(3)
      + ' + ' + (v.out * 100).toFixed(0) + '%×' + v.pOut.toFixed(3) + '）\n'
      + '  C 档位系数 = ' + v.C.toFixed(5) + '（' + tierName(v.mask)
      + '档的标定系数；四档依次是 0.2444 / 0.3756 / 0.5689 / 0.8000。'
      + '它等于「该档套餐价 ÷ 按量付费价」，所以永远小于 1）\n\n'
      + '公式：\n'
      + '  实付(元) = A\n'
      + '  额度(token) = A ÷ (B × C) × 1000000\n\n'
      + '请回答：\n'
      + '  1. 实付是多少元？\n'
      + '  2. 额度是多少 token？\n'
      + '  3. 页面显示实付 ' + v.pay.toFixed(2) + ' 元、额度 ' + num(v.tok)
      + ' token，与你的计算是否一致？\n\n'
      + '算完后再帮我做一次对照：把 C 换成 0.2444（初级档系数），'
      + '其余不变，额度变成多少？实付会不会变？'
      + '如果只有额度变、实付不变，说明「档位系数只影响给多少 token，'
      + '不影响你要付的钱」，请确认这个理解对不对。\n';
  }

  /**
   * 把文本放进剪贴板（带老浏览器兜底）
   *
   * @param {string}   s    要复制的文本
   * @param {Function} done 成功回调（按钮改「已复制」）
   */
  function copy(s, done) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(s).then(done, function () {
        // 见 user-shop-buy.js 同处注释：window.App 恒为 undefined
      if (App.flash) App.flash('复制失败，请手动选择文本', true);
      });
      return;
    }
    // 老浏览器兜底：临时 textarea + execCommand
    const ta = document.createElement('textarea');
    ta.value = s;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); done(); } catch (e) {
      // 见 user-shop-buy.js 同处注释：window.App 恒为 undefined
      if (App.flash) App.flash('复制失败，请手动选择文本', true);
    }
    document.body.removeChild(ta);
  }

  return { text: text, copy: copy, num: num };
})();
