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

   ## 为什么跨档倍数 D 用 pay_fen ÷ price_fen 反推

   后端已经按用户档位算好了 pay_fen，两者相除就是这次实际生效的倍数。
   自己再查一遍档位表等于把「谁跨几档」的逻辑抄第二份——抄的那份迟早
   与 productprice.go 漂移，而漂移的结果是页面写的倍数与实扣不符。

   豁免：214 行（200 目标线之上，240 死线之下）。原因：本文件是「把
   一张商品卡拆成 A/B/C/D 四个变量 + 拼可复制文本」这一条链，四个变量的
   收集、表格渲染、复制文案三段共用同一份 collect() 结果；拆开就要把
   这份结果当参数在三处传，反而看不出它们描述的是同一张卡片。

   依赖：window.PlanPricing（plan-pricing.js）
   ============================================================ */
'use strict';

window.ShopPlanVars = (() => {
  const P = window.PlanPricing;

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

  /** 该商品是否是「峰谷各半版」（判据与后端 planVersionBalanced 一致） */
  function isBalanced(p) {
    return /峰谷各半版/.test(String((p && p.remark) || ''));
  }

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
    return P.planBaseUnitFor ? P.planBaseUnitFor(mask, isBalanced(p)) : P.planBaseUnit();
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
    const payFen = +p.pay_fen > 0 ? +p.pay_fen : +p.price_fen;
    const D = A > 0 ? Math.round(payFen / (+p.price_fen) * 100) / 100 : 1;
    // B 的三个构成项：全部用后端下发的峰价与占比现算
    const hit = b ? b.hit : 0;
    const out = b ? b.outRatio : 0;
    const miss = b ? Math.max(0, 1 - hit - out) : 0;
    const peak = (b && b.peak) || { input: 0, output: 0, cached: 0 };
    return {
      A: A, pay: payFen / 100, tok: tok, B: B, C: C, D: D, mask: mask,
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

  /**
   * 可复制的验算文本
   *
   * 拼成「变量 + 公式 + 要算的两问」，用户整段丢给任何 AI 就能验算；
   * 改任意一个变量再问一次，就是「换成别的情况还对不对」。
   */
  function copyText(v, pname) {
    return '请帮我核对这个额度包的计算是否正确，并逐步列出算式。\n\n'
      + '商品：' + pname + '\n\n'
      + '已知变量：\n'
      + '  A 标价 = ' + v.A.toFixed(2) + ' 元（后台填的商品价）\n'
      + '  B 基准单价 = ' + v.B.toFixed(4) + ' 元/百万 token（平台进货价，'
      + '= ' + (v.hit * 100).toFixed(0) + '%×' + v.pCache.toFixed(4)
      + ' + ' + (v.miss * 100).toFixed(0) + '%×' + v.pIn.toFixed(2)
      + ' + ' + (v.out * 100).toFixed(0) + '%×' + v.pOut.toFixed(2) + '）\n'
      + '  C 档位系数 = ' + v.C.toFixed(2) + '（' + tierName(v.mask) + '档的让利系数）\n'
      + '  D 跨档倍数 = ' + v.D.toFixed(2) + '（用户当前档位低于这一档时的加价倍数）\n\n'
      + '公式：\n'
      + '  实付(元) = A × D\n'
      + '  额度(token) = A ÷ (B × C) × 1000000\n\n'
      + '请回答：\n'
      + '  1. 实付是多少元？\n'
      + '  2. 额度是多少 token？\n'
      + '  3. 页面显示实付 ' + v.pay.toFixed(2) + ' 元、额度 ' + num(v.tok)
      + ' token，与你的计算是否一致？\n\n'
      + '算完后再帮我做一次对照：把 C 换成 0.55（初级档系数），'
      + '其余不变，实付和额度各是多少？'
      + '如果两者只有额度变化、实付不变，说明「档位系数只影响给多少 token」，'
      + '请确认这个理解对不对。\n';
  }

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

    const rows = [
      row('A', '标价（元）', v.A.toFixed(2),
        '后台给这个包定的价，商品卡上那个「' + v.A.toFixed(2) + '」就是它。'),
      row('D', '跨档倍数', '×' + v.D.toFixed(2),
        '你的档位比这个包低几档就乘几倍：不跨 1.0、跨 1 档 1.3、'
        + '跨 2 档 1.6、跨 3 档 2.0。当前实际生效 ' + v.D.toFixed(2) + '。'),
      row('B', '基准单价（元/百万 token）', v.B.toFixed(4),
        '平台买 100 万 token 的进货价，由三项按用量比例加权：'
        + (v.hit * 100).toFixed(0) + '% 缓存命中 × ' + v.pCache.toFixed(4)
        + ' = ' + v.cCache.toFixed(4) + '；'
        + (v.miss * 100).toFixed(0) + '% 未命中 × ' + v.pIn.toFixed(2)
        + ' = ' + v.cMiss.toFixed(4) + '；'
        + (v.out * 100).toFixed(0) + '% 输出 × ' + v.pOut.toFixed(2)
        + ' = ' + v.cOut.toFixed(4) + '。三项相加 = ' + v.B.toFixed(4) + '。'),
      row('C', '档位系数', v.C.toFixed(2),
        tierName(v.mask) + '档的让利系数（初级 0.55 / 中级 0.65 / '
        + '高级 0.80 / 最高 0.90）。系数在分母上，所以数字越大、'
        + '同样的钱给的 token 越少。'),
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
      + '实付（元） = A × D = ' + v.A.toFixed(2) + ' × ' + v.D.toFixed(2)
      + ' = <b>' + v.pay.toFixed(2) + '</b><br>'
      + '额度（token） = A ÷ (B × C) × 1000000 = ' + v.A.toFixed(2)
      + ' ÷ (' + v.B.toFixed(4) + ' × ' + v.C.toFixed(2) + ') × 1000000'
      + ' = <b>' + num(v.tok) + '</b><br>'
      + '<span class="pv-note">注意：加价倍数 D 只出现在第一个公式里。'
      + '所以跨档买的时候，钱变多了、token 不变——多付的那部分是'
      + '「这一档的使用权」，不是更多 token。</span></div>'
      + '<div class="pv-copy"><button type="button" id="pv-copy-btn"'
      + ' data-text="' + esc(copyText(v, pname)) + '">复制这段话去问 AI</button>'
      + '<span class="pv-copy-hint">复制后可改任意变量再问一次，验证换档位/换价格是否还对</span></div>'
      + '</div>';
  }

  /** 绑定复制按钮（每次面板重绘都要重绑：DOM 已被替换） */
  function bind() {
    const btn = document.getElementById('pv-copy-btn');
    if (!btn) return;
    btn.addEventListener('click', function () {
      const text = btn.dataset.text || '';
      const done = function () {
        const old = btn.textContent;
        btn.textContent = '已复制';
        setTimeout(function () { btn.textContent = old; }, 1500);
      };
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(done, function () {
          if (window.App && App.flash) App.flash('复制失败，请手动选择文本', true);
        });
        return;
      }
      // 老浏览器兜底：临时 textarea + execCommand
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      try { document.execCommand('copy'); done(); } catch (e) {
        if (window.App && App.flash) App.flash('复制失败，请手动选择文本', true);
      }
      document.body.removeChild(ta);
    });
  }

  return { section: section, bind: bind };
})();
