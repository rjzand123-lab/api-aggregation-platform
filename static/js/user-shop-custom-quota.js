/* ============================================================
   用户端 · 额度包 TAB 的自定义额度包（user-shop-custom-quota.js）

   需求（2026-12-08 原话）：「按照每个档位的那种价格体系去新增一个自定义，
   就是可以选择自定义输入金额，然后购买对应 token 或者输入对应 token
   支付对应金额。你要记得初级、中级、高级、最高，它四个是有差别的哦。」

   四个额度包 TAB 各有一块自定义入口：公式相同、**档位倍率不同**。
   初级 0.55 / 中级 0.65 / 高级 0.80 / 最高 0.90，全部由后端下发。

   本文件只管「一块表单长什么样、点了之后做什么」；换算公式在
   user-shop-custom-quota-calc.js（可单独跑测试，与后端逐字对齐）。

   ## 为什么跨档倍率要显示给用户

   初级用户在第 4 个 TAB 填 10 元，只能买到别人一半的额度。不解释，他会
   认为换算坏了；解释了（「你当前档位低于这一档，按 ×2 计价」），他会明白
   要么升档、要么多付——这正是预设包在做的事。不显示的话，自定义就成了
   绕过跨档加价的漏洞，而用户会先发现、后质疑。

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
      + '<div class="sqc-title">自定义额度包</div>'
      // 说明必须写明「按标准版基准」：货架上现在有全峰版与均衡版两个包，
      // 自定义入口只按全峰版（0.1644）换算。不写的话，用户在均衡版卡片下面
      // 用同样的钱自定义，会发现自己拿到的比卡片上少 13%~19%，以为算错了。
      + '<div class="sqc-sub">自己定金额或额度，按标准版（全峰基准）的公式换算</div>'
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
      const tokens = C.tokensOfPay(ctx, fen, curMask);
      if (!(tokens > 0)) return { err: '金额太小，换算不出额度' };
      return {
        text: '付 ' + W.money(fen / 100, 2) + ' 元，可得 <b>' + group(tokens) + '</b> token'
          + '（' + Q.quotaText(tokens) + '）',
        // payFen 一并带上：支付方式弹窗要显示「商品名 · ¥金额」，
        // 让用户在选扫码还是拉起 App 之前确认自己要付多少。
        payload: { amount: fen, payFen: fen },
      };
    }
    // 按额度：只接受纯整数（token 没有小数）
    if (!/^\d{1,12}$/.test(s)) return { err: '额度请填整数（单位 token）' };
    const tokens = parseInt(s, 10);
    if (!(tokens > 0)) return { err: '额度必须大于 0' };
    const pay = C.payOfTokens(ctx, tokens, curMask);
    if (!pay) return { err: '额度太小，换算不出金额' };
    if (pay < ctx.minFen) return { err: '折合金额低于 ' + W.money(ctx.minFen / 100, 0) + ' 元' };
    if (pay > ctx.maxFen) return { err: '折合金额超过 ' + W.money(ctx.maxFen / 100, 0) + ' 元' };
    // 回显正算额度而不是用户填的数：金额向上取整后实际会多给一点，
    // 页面写的必须是「真的会到账」的那个数。
    const got = C.tokensOfPay(ctx, pay, curMask);
    return {
      text: '付 ' + W.money(pay / 100, 2) + ' 元，可得 <b>' + group(got) + '</b> token'
        + '（' + Q.quotaText(got) + '）',
      payload: { tokens: tokens, payFen: pay },
    };
  }

  /** 绑定（每次面板重绘都要重绑：DOM 已被替换） */
  function bind(onPaid) {
    const box = document.getElementById('sqc');
    if (!box || !ctx) return;
    const input = document.getElementById('sqc-input');
    const btn = document.getElementById('sqc-submit');
    const hint = document.getElementById('sqc-hint');
    const affix = document.getElementById('sqc-affix');
    if (!input || !btn || !hint || !affix) return;

    const reset = () => {
      affix.textContent = mode === 'pay' ? '¥' : 'T';
      input.value = '';
      input.placeholder = mode === 'pay'
        ? W.money(ctx.minFen / 100, 0) + ' ~ ' + W.money(ctx.maxFen / 100, 0) + ' 元'
        : '例如 50000000（token）';
      hint.dataset.err = '0';
      hint.classList.remove('is-err');
      hint.innerHTML = mode === 'pay'
        ? '填金额，下面显示能拿到多少 token；单笔 '
          + W.money(ctx.minFen / 100, 0) + ' ~ ' + W.money(ctx.maxFen / 100, 0) + ' 元。'
        : '填 token 数，下面显示要付多少钱；单笔折合 '
          + W.money(ctx.minFen / 100, 0) + ' ~ ' + W.money(ctx.maxFen / 100, 0) + ' 元。';
    };
    reset();

    // 方向切换：立即生效（分段控件语义，见 ui-design/controls.md）
    box.querySelectorAll('[data-sqc-mode]').forEach(b => {
      b.addEventListener('click', () => {
        if (b.dataset.sqcMode === mode) return;
        mode = b.dataset.sqcMode;
        box.querySelectorAll('[data-sqc-mode]').forEach(x => {
          x.classList.toggle('is-on', x.dataset.sqcMode === mode);
        });
        reset();
        input.focus();
      });
    });

    // 输入即换算：这是本模块的全部价值，不做「点一下才算」
    input.addEventListener('input', () => {
      const r = evaluate(input.value);
      if (r.err) {
        hint.dataset.err = '1';
        hint.classList.add('is-err');
        hint.textContent = r.err;
        return;
      }
      hint.dataset.err = '0';
      hint.classList.remove('is-err');
      // text 含 <b>，由本模块自己拼（没有外部字符串进来），可安全用 innerHTML
      if (r.text) hint.innerHTML = r.text;
    });
    input.addEventListener('keydown', ev => {
      if (ev.key === 'Enter') { ev.preventDefault(); btn.click(); }
    });

    btn.addEventListener('click', () => {
      if (btn.disabled) return;
      const r = evaluate(input.value);
      if (r.err || !r.payload) {
        hint.dataset.err = '1';
        hint.classList.add('is-err');
        hint.textContent = r.err || '请填写金额或额度';
        input.focus();
        return;
      }
      if (!window.ShopPayCreate || !window.ShopPayCreate.runCustom) {
        if (window.App && App.quietErr) {
          App.quietErr(new Error('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试'));
        }
        return;
      }
      const p = Object.assign(
        { tier: curMask, name: '自定义额度包·' + maskName(curMask) }, r.payload);
      window.ShopPayCreate.runCustom(btn, p, onPaid);
    });
  }

  return { configure: configure, section: section, bind: bind };
})();
