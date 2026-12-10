/* ============================================================
   用户端 · 额度包「变量表」（user-shop-plan-vars.js）

   需求（2026-12-08 原话）：「把每个数据是多少、为什么是这个数据放到
   购买页面啊，肯定不是包里面啊，最好告知变量是谁，让别人不懂的可以
   直接复制问 ai，通过改变变量询问是否正确」。

   所以这块**不放在商品卡里**（卡片只放价格与额度），而是放在商品网格
   下方、说明卡上方，回答两件事：

     1. 这张卡片上的每个数字分别是哪个变量、当前值是多少、为什么是这个值；
     2. 把变量与公式拼成一段可复制的文字，用户拿去问任何 AI 都能验算，
        改一个变量再问一次就能自己判断「是不是这样算的」。

   ## 为什么变量值全部现算，不写死

   写死就会出现「页面说 0.1644、后台改成别的价后页面还是 0.1644」——
   用户按页面复算对不上，比不给公式更糟。这里只从两处取数：
   `PlanPricing`（基准单价 / 四档倍率 / 峰价三档）与商品本身
   （price_fen / pay_fen / token_limit），全是后端下发的。

   ## 2026-12-08：D（跨档倍数）已从本表移除

   商品定价撤销了「按买家档位加价」（见 app/productprice.go），买包与
   账号档位无关，D 恒为 1。留在表里会有两个后果：用户以为高档包要多付
   ×1.3/×1.6/×2.0（实际不收），以及他拿这段去问 AI 时公式自相矛盾。

   跨档加价改由**档位系数 C** 表达（0.2444 / 0.3756 / 0.5689 / 0.8000，
   在分母上），也就是「档位越高、同样的钱给的 token 越少」。这一件事已由
   C 与额度公式完整表达，不需要再有一个 D。

   豁免：214 行（200 目标线之上，240 死线之下）。原因：本文件是「把
   一张商品卡拆成 A/B/C/D 四个变量 + 拼可复制文本」这一条链，四个变量的
   收集、表格渲染、复制文案三段共用同一份 collect() 结果；拆开就要把
   这份结果当参数在三处传，反而看不出它们描述的是同一张卡片。

   依赖：window.PlanPricing（plan-pricing.js）
   ============================================================ */
'use strict';

window.ShopPlanVars = (() => {
  const P = window.PlanPricing;
  const Copy = window.ShopPlanCopy;

  /** 分 → 元，两位 */
  function yuan(fen) { return (Math.round(+fen || 0) / 100).toFixed(2); }

  /** 千分位（额度是 8~9 位数，不分位读不出量级） */
  function num(n) { return Math.round(+n || 0).toLocaleString('en-US'); }

  /** 转义：变量名/说明里可能含后台填的商品名 */
  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  /** 档位掩码 → 中文名（与后端 TierMaskName 同一组字） */
  function tierName(mask) {
    return ({ 1: '初级', 2: '中级', 4: '高级', 8: '最高' })[+mask] || '初级';
  }

  // isBalanced 用 ShopQuota.isBalanced：判据只在一处定义（见 user-shop-quota.js）。
  // 本模块比 user-shop.js 后加载，直接取即可。

  /**
   * 该商品的标定基准 B（元/百万 token）
   *
   * 三个取值全部由后端下发（?route=plan_pricing 的 plan_base_unit*），
   * 与 app.PlanBaseUnitByVersion 同源：
   *
   *   全峰版            0.1644
   *   均衡版·初级/中级   0.1430（只多给 15%，免费池容量有限）
   *   均衡版·高级/最高   0.1335（多给 23%）
   *
   * 前端不做任何比例换算：按比例反推的数值后端一调价就会悄悄错，
   * 而错的表现是「页面写的 B 与卡片上的额度对不上」。
   */
  function baseUnitOf(p, mask) {
    const bal = window.ShopQuota && window.ShopQuota.isBalanced
      ? window.ShopQuota.isBalanced(p) : false;
    return P.planBaseUnitFor ? P.planBaseUnitFor(mask, bal) : P.planBaseUnit();
  }

  /**
   * 把一张商品卡的数字拆成变量
   *
   * @param {object} p    商品（需 price_fen / pay_fen / token_limit）
   * @param {number} mask 该商品所在档位掩码
   * @returns {object|null} 基准未就绪或缺字段时返回 null（不编数字）
   */
  function collect(p, mask) {
    if (!P || !P.ready() || !p) return null;
    const b = P.currentBasis();
    // ## B 必须按商品版本取（2026-12-08 两版上架后）
    //
    // 货架上同一价位有两个包：全峰版 B=0.1644、均衡版 B=0.1335
    // （初级/中级均衡版 0.1430）。PlanPricing.planBaseUnit() 只给全峰版，
    // 均衡版商品若也用它，页面会算出「该给 6623 万」而卡片写 8156 万——
    // 用户一验就发现两个数对不上。
    //
    // 判据用备注（导入时写入的版本事实），与后端 app.PlanBaseUnitForProduct
    // 同源；不看商品名，名字是管理员可改的展示文案。
    const B = baseUnitOf(p, mask);
    const C = P.tierMultiplier(mask);
    const A = (+p.price_fen || 0) / 100;
    const tok = +p.token_limit || 0;
    if (!(A > 0) || !(tok > 0) || !(B > 0) || !(C > 0)) return null;
    // 2026-12-08：不再算 D（跨档倍数）。商品不按买家档位加价，它恒为 1，
    // 算出来只会让下面误以为「实付 = A × D」。实付就是标价 A。
    const payFen = +p.pay_fen > 0 ? +p.pay_fen : +p.price_fen;
    // B 的三个构成项：全部用后端下发的峰价与占比现算
    const hit = b ? b.hit : 0;
    const out = b ? b.outRatio : 0;
    const miss = b ? Math.max(0, 1 - hit - out) : 0;
    const peak = (b && b.peak) || { input: 0, output: 0, cached: 0 };
    return {
      A: A, pay: payFen / 100, tok: tok, B: B, C: C, mask: mask,
      hit: hit, miss: miss, out: out,
      pIn: peak.input, pCache: peak.cached, pOut: peak.output,
      // 三项加权，用于展示 B 的来历
      cCache: hit * peak.cached,
      cMiss: miss * peak.input,
      cOut: out * peak.output,
    };
  }

  /** 一行变量：变量名 / 是什么 / 当前值 / 为什么 */
  function row(sym, name, value, why) {
    return '<tr>'
      + '<td class="pv-sym">' + esc(sym) + '</td>'
      + '<td>' + esc(name) + '</td>'
      + '<td class="pv-val">' + value + '</td>'
      + '<td class="pv-why">' + why + '</td>'
      + '</tr>';
  }

  // 可复制的验算文本在 user-shop-plan-copy.js（2026-12-08 从本文件拆出：
  // 本文件到 254 行超死线）。那边只管拼文本与写剪贴板，本文件管表格结构。

  /**
   * 整块 HTML
   *
   * @param {Array}  items  当前 TAB 的商品（已按价格升序）
   * @param {number} mask   当前 TAB 的档位掩码
   * @returns {string} 无可用商品或基准未就绪时返回空串（整块不显示）
   */
  function section(items, mask) {
    if (!P || !P.ready()) return '';
    const p = (items || [])[0];
    const v = collect(p, mask);
    if (!v) return '';
    const pname = esc(p.name || '额度包');

    // ## 2026-12-08 删掉「跨档倍数 D」
    //
    // 商品定价已撤销「按买家档位加价」（见 app/productprice.go）：
    // 谁买都是标价。旧的 D 恒为 1，还留在页面上会有两个后果：
    //   ① 用户以为买高档包要多付 ×1.3/×1.6/×2.0，实际不收——白吓退；
    //   ② 他拿这段去问 AI，AI 会说「你的页面公式与结论矛盾」。
    // 跨档加价没有消失，只是改由**包倍率**表达（高档包更贵、额度更少），
    // 那件事在下面的 C 与额度公式里已经完整体现，不需要再来一个 D。
    const rows = [
      row('A', '标价（元）', v.A.toFixed(2),
        '后台给这个包定的价，商品卡上那个「' + v.A.toFixed(2) + '」就是它。'
        + '所有人买都是这个价，与你的账号档位无关。'),
      // B 用 5 位：新基准 0.20561，只留 4 位会变 0.2056，用户按页面数字
      // 复算会与卡片额度差几万个 token——「可自证」是这张卡的唯一卖点。
      row('B', '基准单价（元/百万 token）', v.B.toFixed(5),
        '平台买 100 万 token 的进货价，由三项按用量比例加权：'
        + (v.hit * 100).toFixed(0) + '% 缓存命中 × ' + v.pCache.toFixed(5)
        + ' = ' + v.cCache.toFixed(5) + '；'
        + (v.miss * 100).toFixed(0) + '% 未命中 × ' + v.pIn.toFixed(3)
        + ' = ' + v.cMiss.toFixed(5) + '；'
        + (v.out * 100).toFixed(0) + '% 输出 × ' + v.pOut.toFixed(3)
        + ' = ' + v.cOut.toFixed(5) + '。三项相加 = ' + v.B.toFixed(5) + '。'),
      row('C', '档位系数', v.C.toFixed(4),
        tierName(v.mask) + '档的标定系数（初级 0.2444 / 中级 0.3756 / '
        + '高级 0.5689 / 最高 0.8000）。系数在<b>分母</b>上，所以数字越大、'
        + '同样的钱给的 token 越少——这是「档位越高单价越贵」的全部原因。'
        + '这四个数是「该档套餐价 ÷ <b>按量付费价</b>」，最高档 0.8 意味着'
        + '买包比按量付省 20%，初级档省 76%。'),
      row('token', '额度（token）', num(v.tok),
        '卡片上显示的那个额度，就是按上面四个数算出来的结果。'),
    ].join('');

    return '<div class="pv-card" id="pv-card">'
      + '<h3>这张卡上的数字是怎么来的</h3>'
      + '<p class="pv-lead">以 <b>' + pname + '</b> 为例。'
      + '下面每个数字都写了它是谁、当前值、为什么是这个值——'
      + '把最下面那段话复制去问任何 AI，都能自己验算。</p>'
      + '<table class="pv-table"><thead><tr>'
      + '<th>变量</th><th>是什么</th><th>当前值</th><th>为什么是这个值</th>'
      + '</tr></thead><tbody>' + rows + '</tbody></table>'
      + '<div class="pv-formula"><b>两个公式</b><br>'
      + '实付（元） = A = <b>' + v.A.toFixed(2) + '</b>'
      + '<span class="pv-note-inline">（就是标价，没有乘法）</span><br>'
      + '额度（token） = A ÷ (B × C) × 1000000 = ' + v.A.toFixed(2)
      + ' ÷ (' + v.B.toFixed(5) + ' × ' + v.C.toFixed(5) + ') × 1000000'
      + ' = <b>' + num(v.tok) + '</b><br>'
      + '<span class="pv-note">注意 C 在<b>分母</b>上：C 越大，同样的钱给的 token 越少。'
      + '四档的 C 是 0.2444 / 0.3756 / 0.5689 / 0.8000，所以档位越高单价越贵——'
      + '贵的是「更好的渠道 + 更宽的限速」，不是更多 token。'
      + '四档 C 全部小于 1，所以<b>买包永远比按量付便宜</b>'
      + '（最高档省 20%，初级档省 76%）。'
      + '按量付费价本身 = 官方价 × 0.8，所以套餐相对官方价还要再乘 0.8：'
      + '四档分别是官方价的 <b>19.6% / 30.0% / 45.5% / 64.0%</b>，'
      + '全部比官方便宜。注意最高档是官方 64%，不是 80%——'
      + '80% 是<b>按量付费</b>相对官方价的比例。</span></div>'
      + '<div class="pv-copy"><button type="button" id="pv-copy-btn"'
      // data-text 只作为「点了才有值」的兜底：真正复制时由 bind 现拼
      // （见 user-shop-plan-copy.js），避免属性里的换行被 HTML 规范折叠。
      + ' data-text="' + esc(Copy ? Copy.text(v, pname) : '') + '">复制这段话去问 AI</button>'
      + '<span class="pv-copy-hint">复制后可改任意变量再问一次，验证换档位/换价格是否还对</span></div>'
      + '</div>';
  }

  /** 绑定复制按钮（每次面板重绘都要重绑：DOM 已被替换） */
  function bind() {
    const btn = document.getElementById('pv-copy-btn');
    if (!btn) return;
    btn.addEventListener('click', function () {
      if (!Copy) return;
      const done = function () {
        const old = btn.textContent;
        btn.textContent = '已复制';
        setTimeout(function () { btn.textContent = old; }, 1500);
      };
      Copy.copy(btn.dataset.text || '', done);
    });
  }

  return { section: section, bind: bind };
})();
