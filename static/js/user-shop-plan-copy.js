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
  /**
   * B 的来历（纯文本，变量表与复制给 AI 的文案共用，避免两处写法漂移）。
   * 三种版本的 derivation 不同：全峰 / 峰谷各半 / 初中级只多给 15%。
   */
  function basis(v) {
    // 占比由后端下发（当前 95% 命中 / 4.4% 未命中 / 0.6% 输出），
    // 不写死：写死会在后台调占比后与页面上的数对不上。
    const pct = x => (x * 100).toFixed(x * 100 % 1 === 0 ? 0 : 1) + '%';
    const structure = '固定标定结构为 ' + pct(v.hit) + ' 命中、' + pct(v.miss)
      + ' 未命中、' + pct(v.out) + ' 输出（未命中 = 1 - 命中 - 输出，三项合计 100%）。';
    if (v.valley) {
      return '谷价版 B 的来历：三项全按谷价加权（命中缓存 / 未命中输入 / 输出'
        + '都用谷价）。谷价 = 峰价 ÷ 2，加权是线性的，所以 B 正好是'
        + '全峰基准的一半（' + (+v.b100).toFixed(5) + ' ÷ 2 ≈ '
        + v.B.toFixed(5) + '）。'
        + '这个包<b>只能在谷时使用</b>（高峰时段：工作日 9:00–12:00、'
        + '14:00–18:00；周末与法定节假日全天为谷时），成本假设才成立。';
    }
    if (v.lite) {
      return '初级/中级均衡版不做峰谷各半加权，而是在全峰基准上多给 15%：'
        + 'B = 全峰基准 ' + (+v.b100).toFixed(5) + ' ÷ 1.15 ≈ '
        + v.B.toFixed(5) + '。' + structure
        + '这样做是为了控制免费渠道池的并发压力。';
    }
    if (v.balanced) {
      return '高级/最高均衡版按峰谷各半加权：'
        + 'B = ' + pct(v.hit) + '×(峰缓存 ' + v.pCache.toFixed(5) + ' + 谷缓存 '
        + v.oCache.toFixed(5) + ')/2'
        + ' + ' + pct(v.miss) + '×(峰输入 ' + v.pIn.toFixed(5) + ' + 谷输入 '
        + v.oIn.toFixed(5) + ')/2'
        + ' + ' + pct(v.out) + '×(峰输出 ' + v.pOut.toFixed(5) + ' + 谷输出 '
        + v.oOut.toFixed(5) + ')/2'
        + ' ≈ ' + v.B.toFixed(5) + '。';
    }
    return '全峰版按高峰价加权：B = ' + pct(v.hit) + '×缓存 ' + v.pCache.toFixed(5)
      + ' + ' + pct(v.miss) + '×未命中输入 ' + v.pIn.toFixed(5)
      + ' + ' + pct(v.out) + '×输出 ' + v.pOut.toFixed(5)
      + ' ≈ ' + v.B.toFixed(5) + '。' + structure;
  }

  function text(v, pname) {
    if (!v) return '';
    // ## 2026-12-08 删掉「D 跨档倍数」与「实付 = A × D」
    //
    // 商品不再按买家档位加价，D 恒为 1。留着它会有两个后果：
    //   ① 用户拿这段去问 AI，AI 会指出「实付 = A × D 与实付 = A 矛盾」；
    //   ② 这段文本的全部意义是让用户自己验算，公式自相矛盾等于自毁。
    return '请帮我核对这个额度包的额度计算是否正确，并逐步列出算式。\n\n'
      + '商品：' + pname + '\n\n'
      + '已知变量：\n'
      + '  A 标价 = ' + v.A.toFixed(2) + ' 元（商品售价，所有人相同）\n'
      + '  B 额度标定基准 = ' + v.B.toFixed(5) + ' 元/百万 token。'
      + '注意：B 只是定价参数，不是平台真实进货价。\n'
      + basis(v) + '\n'
      + '  C 档位系数 = ' + v.C.toFixed(5) + '（' + tierName(v.mask)
      + '档，由后端下发；在公式分母上，C 越大额度越少）\n'
      + '  商品实际额度 = ' + num(v.tok) + ' token\n\n'
      + '公式：\n'
      + '  实付(元) = A\n'
      + '  额度(token) = A ÷ (B × C) × 1000000\n\n'
      + '请回答：\n'
      + '  1. 按上面的 A、B、C 计算，额度是多少 token？\n'
      + '  2. 与页面的 ' + num(v.tok) + ' 是否一致？若有少量差异，是否来自四舍五入？\n'
      + '  3. 把 C 换成另一个正数、其余不变，额度和实付分别怎么变？'
      + '请确认：C 只影响给多少额度，不影响售价。\n\n'
      + '如果你还要比较「套餐 / 本站按量 / 官方 API」，请注意：\n'
      + '  - 三者必须使用同一个命中率、输出占比和高峰/谷时口径；\n'
      + '  - 套餐额度固定，不随命中率变化；\n'
      + '  - 按量与官方可购 token = 金额 ÷ 三项加权单价 × 1000000；\n'
      + '  - 未命中率 = 1 - 命中率 - 输出率，三项合计必须为 100%；\n'
      + '  - 不要把这里的 B 当成按量价或官方价。\n';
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

  return { text: text, copy: copy, num: num, basis: basis, tierName: tierName };
})();
