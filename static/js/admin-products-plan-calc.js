/* ============================================================
   后台 · 额度包售价 ↔ token 自动换算 UI（admin-products-plan-calc.js）

   从 admin-products-form.js 拆出（2026-12-06）：那边加完换算后 274 行，
   超 240 死线。拆的依据是职责——本文件只负责「两个按钮 + 一行只读提示」，
   不碰表单提交与校验。

   计算本身在 plan-pricing.js（纯函数，前后端共用一套公式）。

   依赖：window.PlanPricing、AdminProductsUtil（yuanToFen / readMask）
   ============================================================ */
'use strict';

window.AdminProductsPlanCalc = (() => {
  const U = window.AdminProductsUtil;

  /** 取表单字段（与 admin-products-form.js 的 fld 同义） */
  function fld(name) {
    return document.querySelector('#prod-form [name="' + name + '"]');
  }

  /**
   * 绑定换算控件
   *
   * ## 为什么是两个显式按钮而不是自动覆盖
   *
   * 自动覆盖会让管理员改价格时 token 静默变化——他可能只想改价，
   * 结果额度也跟着变了，保存后才发现。两个按钮把「改哪个」的
   * 决定权留在人手里。
   *
   * ## 下方只读提示为什么不写输入框
   *
   * 只显示「当前组合相当于按量的 X%」，让管理员随时知道偏离目标多少。
   * 只读反馈不会覆盖任何已填的值。
   */
  function bind() {
    const P = window.PlanPricing;
    const out = document.getElementById('plan-calc-out');
    const btnTok = document.getElementById('plan-fill-token');
    const btnPrice = document.getElementById('plan-fill-price');
    if (!P || !out || !btnTok || !btnPrice) return;

    const priceEl = fld('price');
    const tokenEl = fld('token_limit');
    if (!priceEl || !tokenEl) return;

    /** 当前勾选的档位掩码 */
    const mask = () => {
      try { return U.readMask('prod'); } catch (e) { return 0; }
    };

    /** 刷新只读提示 */
    function refresh() {
      const fen = U.yuanToFen(priceEl.value);
      const tok = +tokenEl.value || 0;
      if (!fen || !tok) {
        out.textContent = '填好售价与 token 后这里显示实际折扣';
        out.classList.remove('is-warn', 'is-ok');
        return;
      }
      const a = P.analyze(fen, tok);
      const pct = (1 - a.ratio) * 100;
      const target = (1 - P.discountFor(mask())) * 100;
      // 偏离目标超过 5 个百分点才标红：取整与人工微调都会带来小偏差，
      // 每次都报警会让提示失去意义
      const off = Math.abs(pct - target) > 5;
      out.classList.toggle('is-warn', off);
      out.classList.toggle('is-ok', !off);
      out.textContent = '包单价 ¥' + a.perMillion.toFixed(4)
        + '/百万 · 比按量便宜 ' + pct.toFixed(0) + '%'
        + '（本档目标 ' + target.toFixed(0) + '%）';
    }

    btnTok.addEventListener('click', () => {
      const fen = U.yuanToFen(priceEl.value);
      if (!fen) { App.flash('先填售价', true); return; }
      const m = mask();
      if (!m) { App.flash('先勾选解锁档位', true); return; }
      tokenEl.value = P.tokensForPrice(fen, m);
      refresh();
    });

    btnPrice.addEventListener('click', () => {
      const tok = +tokenEl.value || 0;
      if (!tok) { App.flash('先填 token 总额度', true); return; }
      const m = mask();
      if (!m) { App.flash('先勾选解锁档位', true); return; }
      priceEl.value = P.priceForTokens(tok, m).toFixed(2);
      refresh();
    });

    // 三个输入都会影响提示：价格、token、档位
    [priceEl, tokenEl].forEach(el => el.addEventListener('input', refresh));
    document.querySelectorAll('#prod-tiers input[type=checkbox]')
      .forEach(cb => cb.addEventListener('change', refresh));
    refresh();
  }

  return { bind };
})();
