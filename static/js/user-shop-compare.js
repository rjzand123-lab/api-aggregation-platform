/* ============================================================
   用户端 · 额度包对比弹窗（DOM 与交互）

   每张商品卡一个「对比能买多少」按钮。弹窗内：
     · 缓存命中率：用户自由填写（百分数，只显示 % 后缀）
     · 输出占比：0～0.6%，超过直接提示
     · 未命中率：100% - 命中 - 输出，自动计算
     · 三笔结果：本额度包 / 本站按量 / 官方 API
     · 逐项价格来源与公式，可复制去问 AI

   数值计算在 user-shop-compare-calc.js，本文件不另写一套公式。
   ============================================================ */
'use strict';

window.ShopCompare = (() => {
  const Calc = window.ShopCompareCalc;
  const esc = App.esc;
  let current = null;
  
  function cmpNum(n) { return Math.round(+n || 0).toLocaleString('en-US'); }
  function cmpPct(x, digits) { return (x * 100).toFixed(digits == null ? 2 : digits) + '%'; }
  function cmpMoney(n) { return '¥' + (+n || 0).toFixed(6); }
  function cmpFactor(n) {
    return (+n || 1).toFixed(3).replace(/0+$/, '').replace(/\.$/, '');
  }
  function cmpInputPct(n) {
    return (+n || 0).toFixed(3).replace(/0+$/, '').replace(/\.$/, '');
  }

  function cmpRow(label, value, cls) {
    return '<div class="cmp-row' + (cls ? ' ' + cls : '') + '">'
      + '<span>' + label + '</span><b>' + value + '</b></div>';
  }

  /** 生成可复制的完整验算文本 */
  function buildCopyText(r, name) {
    const time = r.valley ? '全部按谷价'
      : (r.balanced ? '高峰50%+谷价50%' : '全部按高峰价');
    return '请逐项核对下面这笔额度包对比，列出算式并指出是否有口径错误。\n\n'
      + '商品：' + name + '\n'
      + '实付：' + r.yuan.toFixed(2) + ' 元\n'
      + '时间口径：' + time + '\n'
      + '用量结构（占全部 token，三项之和 100%）：'
      + '缓存命中 ' + cmpPct(r.hit) + '，未命中 ' + cmpPct(r.miss)
      + '，输出 ' + cmpPct(r.out) + '\n'
      + '核算汇率：1 美元 = ' + r.fx + ' 元人民币\n\n'
      + '官方峰价（元/百万 token）：命中 ' + r.official.peak_cached
      + '，未命中 ' + r.official.peak_input + '，输出 ' + r.official.peak_output + '\n'
      + '官方谷价：命中 ' + r.official.off_cached
      + '，未命中 ' + r.official.off_input + '，输出 ' + r.official.off_output + '\n'
      + '本站按量所选模型：' + r.payg.model + '\n'
      + '本站峰价：命中 ' + r.payg.peak_cached + '，未命中 ' + r.payg.peak_input
      + '，输出 ' + r.payg.peak_output + '\n'
      + '本站谷价：命中 ' + r.payg.off_cached + '，未命中 ' + r.payg.off_input
      + '，输出 ' + r.payg.off_output + '\n'
      + '同档标准跨档倍数：' + r.payg.cross_factor + '\n'
      + '你的账号实际跨档倍数：' + r.yourFactor + '（只作用于按量，买包不加价）\n\n'
      + '公式：\n'
      + '  未命中率 = 1 - 命中率 - 输出率\n'
      + '  加权单价 = 命中×缓存价 + 未命中×输入价 + 输出×输出价\n'
      + (r.valley ? '  谷价版的每个价格直接用谷价（= 峰价 / 2）\n'
        : r.balanced ? '  均衡版的每个价格 = (峰价 + 谷价) / 2\n' : '')
      + '  同样的钱可买 token = 金额 ÷ 加权单价 × 1000000\n'
      + '  套餐可买量就是商品的 token 总数，不随命中率变化\n\n'
      + '页面结果：\n'
      + '  额度包 ' + cmpNum(r.qPack) + ' token\n'
      + '  本站按量（同档标准价）' + cmpNum(r.qPayg) + ' token（单价 ' + r.paygUnit.toFixed(6) + '）\n'
      + (r.yourFactor > 1 ? '  你的账号跨档按量 ' + cmpNum(r.qYourPayg)
        + ' token（单价 ' + r.yourPaygUnit.toFixed(6) + '，倍数 ' + cmpFactor(r.yourFactor) + '）\n' : '')
      + '  官方 API ' + cmpNum(r.qOfficial) + ' token（单价 ' + r.officialUnit.toFixed(6) + '）\n'
      + '  套餐折合 ' + r.packUnit.toFixed(6) + ' 元/百万 token\n\n'
      + '请核对：套餐是否大于按量、按量是否大于官方；如果结论不成立，'
      + '请说明是价格、占比还是单位出了问题。\n';
  }

  function resultHTML(r) {
    if (r.error) return '<p class="cmp-error">' + esc(r.error) + '</p>';
    const orderOK = r.packGtPayg && r.paygGtOfficial;
    const yourPackOK = r.qPack > r.qYourPayg;
    const yourOfficialOK = r.qYourPayg > r.qOfficial;
    const flag = (ok, yes, no) => '<span class="' + (ok ? 'cmp-ok' : 'cmp-bad') + '">'
      + (ok ? yes : no) + '</span>';
    return '<div class="cmp-results">'
      + cmpRow('① 这个额度包', cmpNum(r.qPack) + ' token', 'cmp-primary')
      + cmpRow('② 同样的钱走本站按量（同档标准价）', cmpNum(r.qPayg) + ' token')
      + (r.yourFactor > 1 ? cmpRow('②′ 你的账号跨档按量（×'
        + cmpFactor(r.yourFactor) + '）', cmpNum(r.qYourPayg) + ' token') : '')
      + cmpRow('③ 同样的钱走官方 API', cmpNum(r.qOfficial) + ' token')
      + '</div>'
      + '<div class="cmp-checks">'
      + flag(r.packGtPayg, '✓ 套餐多于按量', '✗ 套餐少于按量')
      + flag(r.paygGtOfficial, '✓ 按量多于官方', '✗ 按量少于官方')
      + flag(r.packGtOfficial, '✓ 套餐多于官方', '✗ 套餐少于官方')
      + (r.yourFactor > 1
        ? flag(yourPackOK, '✓ 套餐多于你的跨档按量', '✗ 套餐少于你的跨档按量')
          + flag(yourOfficialOK, '✓ 你的跨档按量多于官方', '✗ 你的跨档按量少于官方')
        : '')
      + '</div>'
      + '<p class="cmp-order">' + (orderOK
        ? '同档标准价下满足：额度包 > 本站按量 > 官方。'
        : '当前假设下，同档标准价的比较有不成立项；命中率越低，官方未命中成本越高，'
          + '命中率越高则官方可买量越多。请以你自己的用量结构为准。')
      + (r.yourFactor > 1
        ? (yourPackOK && yourOfficialOK
          ? ' 你的账号跨档实际价也满足上述顺序。'
          : ' 你的账号存在跨档加价，实际按量比较见上面的②′与红标；'
            + '「同档标准价成立」不等于「你的跨档实际价也成立」。')
        : '') + '</p>'
      + (r.valley
        ? '<p class="cmp-note"><b>谷价版：高峰时段不可用。</b>本包只能'
          + '在谷时使用（谷时 = 工作日 9:00–12:00、14:00–18:00 之外，'
          + '以及周末 / 法定节假日全天）。高峰时段的调用不会消耗本包额度'
          + '——按你的密钥设置走余额或直接拒绝。'
          + '成本假设「全部用量在谷时」，所以比价按全谷价口径。</p>'
        : r.balanced
        ? '<p class="cmp-note"><b>均衡版限制：</b>高峰时段最多使用 '
          + cmpNum(r.peakCap) + ' token（包总量的 50%）；谷时不单独设 50% 上限，'
          + '但峰时 + 谷时合计不能超过 ' + cmpNum(r.qPack) + ' token。</p>'
        : '<p class="cmp-note"><b>全峰版：</b>本对比全部按高峰价计算；'
          + '实际在谷时使用不会多扣额度，只是成本更低。</p>')
      + '<details class="cmp-details"><summary>每个价格和数字是怎么来的</summary>'
      + '<p>金额 ¥' + r.yuan.toFixed(2) + '。占比合计：命中 ' + cmpPct(r.hit)
      + ' + 未命中 ' + cmpPct(r.miss) + ' + 输出 ' + cmpPct(r.out) + ' = 100%。</p>'
      + '<p><b>官方峰价</b>（元/百万）：缓存命中 ' + r.official.peak_cached
      + '，未命中输入 ' + r.official.peak_input + '，输出 ' + r.official.peak_output
      + '；谷价：' + r.official.off_cached + ' / ' + r.official.off_input
      + ' / ' + r.official.off_output
      + '。来源：DeepSeek 刊例美元价 × 核算汇率 ' + r.fx + '；谷价为峰价一半。</p>'
      + '<p><b>档位折扣由管理员后台变量控制</b>：各档位相对官方价的百分比在后台'
      + '「额度包参数」页配置，改完保存即生效。当前该档位按量价 = 官方价 × '
      + (r.tierPct ? (r.tierPct * 100).toFixed(0) + '%' : '（未下发）')
      + '；页面上的按量价已按这个百分比算好。</p>'
      + '<p><b>本站按量</b>取该档位最贵的可用模型 ' + esc(r.payg.model)
      + '，避免低估你的按量支出。主比较使用同档标准价（倍数 '
      + r.payg.cross_factor + '）；你的实际跨档倍数另列在结果②′。峰价：命中 ' + r.payg.peak_cached + ' / 输入 ' + r.payg.peak_input
      + ' / 输出 ' + r.payg.peak_output + '；谷价：' + r.payg.off_cached
      + ' / ' + r.payg.off_input + ' / ' + r.payg.off_output + '。</p>'
      + '<pre class="cmp-formula">未命中 = 1 - 命中率 - 输出率\n'
      + '加权单价 = 命中率×缓存价 + 未命中率×输入价 + 输出率×输出价\n'
      + (r.valley ? '谷价版单价 = 三项全部用谷价（= 峰价 / 2）\n'
        : r.balanced ? '均衡版单价 = (峰价加权 + 谷价加权) / 2\n' : '')
      + '可购 token = 金额 ÷ 加权单价 × 1,000,000\n\n'
      + '本站按量单价（同档标准）= ' + r.paygUnit.toFixed(6) + ' 元/百万 token\n'
      + (r.yourFactor > 1 ? '你的跨档按量单价 = 同档单价 × ' + cmpFactor(r.yourFactor)
        + ' = ' + r.yourPaygUnit.toFixed(6) + ' 元/百万 token\n' : '')
      + '官方单价 = ' + r.officialUnit.toFixed(6) + ' 元/百万 token\n'
      + '套餐折合 = ' + r.packUnit.toFixed(6) + ' 元/百万 token</pre>'
      + (r.yourFactor > 1 ? '<p class="cmp-note">你的账号当前需要跨 '
        + '档调用：实际按量价是同档标准价的 ' + cmpFactor(r.yourFactor)
        + ' 倍，所以「你的跨档按量」可购量更少；买这个包不按该倍数加价。</p>' : '')
      + '<p class="cmp-warn">这是按你填写的结构做的估算，不是账单。'
      + '套餐额度是固定的；按量和官方的数字会随命中率、输出占比变化。'
      + '官方价仅作同尺度参照，不代表每个档位都由官方源提供。</p>'
      + '</details>'
      + '<div class="cmp-actions"><button type="button" class="btn" id="cmp-copy">'
      + '复制完整验算过程去问 AI</button></div>';
  }

  function renderCompare() {
    if (!current) return;
    const hitEl = document.getElementById('cmp-hit');
    const outEl = document.getElementById('cmp-out');
    const missEl = document.getElementById('cmp-miss');
    const box = document.getElementById('cmp-result');
    if (!hitEl || !outEl || !box) return;
    const hitRaw = hitEl.value;
    const outRaw = outEl.value;
    const hit = Number(hitRaw);
    const out = Number(outRaw);
    const miss = 100 - hit - out;
    const blank = String(hitRaw).trim() === '' || String(outRaw).trim() === '';
    missEl.value = !blank && Number.isFinite(miss) ? miss.toFixed(2) : '—';
    const r = Calc.calculate(current.product, hitRaw, outRaw);
    current.result = r;
    box.innerHTML = resultHTML(r);
    const copyBtn = document.getElementById('cmp-copy');
    if (copyBtn && !r.error) {
      copyBtn.addEventListener('click', () => {
        const text = buildCopyText(r, current.name);
        if (window.ShopPlanCopy) window.ShopPlanCopy.copy(text, () => {
          copyBtn.textContent = '已复制';
          setTimeout(() => { copyBtn.textContent = '复制完整验算过程去问 AI'; }, 1500);
        });
      });
    }
  }

  function openCompare(product) {
    if (!Calc || !product || !product.compare) return;
    current = { product: product, name: product.name || '额度包', result: null };
    const c = product.compare;
    const hit = cmpInputPct(c.default_hit * 100);
    const out = cmpInputPct(c.default_out * 100);
    const maxOut = cmpInputPct(c.max_out * 100);
    const html = '<div class="modal modal-wide cmp-modal">'
      + '<h3>' + esc(current.name) + ' · 三笔账对比</h3>'
      + '<p class="modal-sub">同一个金额、同一个用量结构，比较额度包 / 本站按量 / 官方 API</p>'
      + '<button type="button" class="modal-close" data-close aria-label="关闭">✕</button>'
      + '<div class="cmp-inputs">'
      + '<label>缓存命中率<div class="cmp-input"><input id="cmp-hit" type="number" '
      + 'min="0" max="100" step="any" value="' + hit + '"><span>%</span></div></label>'
      + '<label>输出占比<div class="cmp-input"><input id="cmp-out" type="number" '
      + 'min="0" max="' + maxOut + '" step="any" value="' + out + '"><span>%</span></div>'
      + '<small>上限 ' + maxOut + '%</small></label>'
      + '<label>未命中率（自动）<div class="cmp-input"><input id="cmp-miss" '
      + 'type="text" readonly value="2.50"><span>%</span></div>'
      + '<small>= 100% - 命中 - 输出</small></label>'
      + '</div>'
      + '<div id="cmp-result"></div>'
      + '<div class="modal-actions"><button type="button" class="btn primary" '
      + 'data-close>看明白了</button></div>'
      + '</div>';
    App.modal(html);
    setTimeout(() => {
      const hitEl = document.getElementById('cmp-hit');
      const outEl = document.getElementById('cmp-out');
      if (hitEl) hitEl.addEventListener('input', renderCompare);
      if (outEl) outEl.addEventListener('input', renderCompare);
      renderCompare();
    }, 0);
  }

  return { open: openCompare };
})();
