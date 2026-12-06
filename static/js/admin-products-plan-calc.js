/* ============================================================
   后台 · 额度包售价 ↔ token 自动换算 UI（admin-products-plan-calc.js）

   从 admin-products-form.js 拆出（2026-12-06）：那边加完换算后 274 行，
   超 240 死线。拆的依据是职责——本文件只负责「两个按钮 + 一行只读提示」，
   不碰表单提交与校验。

   计算本身在 plan-pricing.js（纯函数，前后端共用一套公式）。

   ## 价格从哪来（2026-12-06 改造）

   旧版本直接用 plan-pricing.js 里写死的 Flash 旧价（1.6/6.4/0.032）。
   price_rules 改成八折后，后台按旧价算出的 token_limit 比应有值少 13.3%。
   现在基准价由 GET ?route=plan_pricing 下发，本文件在 bind() 时先拉取。
   拉不到就**禁用两个按钮**并给出提示——绝不能按旧价静默算出错数，
   那正是这次要修的失败模式。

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
   * 绑定「拆三项」按钮（2026-12-06）
   *
   * 为什么由前端算而不是后端自动拆：三项额度是**商品配置**，一旦保存
   * 就决定用户买到什么。后端自动拆会让管理员看不到具体数字、也改不了
   * 某项（例如想给偏输出的任务多留输出额度）。前端只填初值，人可再改。
   *
   * 舍入：命中/未命中各自四舍五入，输出吸收差额，保证三项之和严格等于
   * 总额度——否则发货后三项加起来与用户看到的总额度对不上。
   */
  function bindSplitParts() {
    const btn = document.getElementById('plan-split-parts');
    if (!btn) return;
    const hitEl = fld('tokens_hit');
    const missEl = fld('tokens_miss');
    const outEl = fld('tokens_out');
    const totalEl = fld('token_limit');
    if (!hitEl || !missEl || !outEl || !totalEl) return;
    btn.addEventListener('click', () => {
      const total = Math.floor(+totalEl.value || 0);
      if (total <= 0) { App.flash('先填 token 总额度', true); return; }
      // ## 2026-12-06 比例从 90/8.5/1.5 改为 93/6/1
      //
      // 旧比例下管理员点这个按钮拆出的三项与货架 24 个包（按 93/6/1 导入）
      // 不一致：输出份会多出 50%，命中份少 3 个百分点。货架不受影响
      // （额度来自 CSV 导入），但这个按钮给出的初值是错的。
      //
      // 比例取自后端下发的 cache_hit / output_ratio，不写死：
      // 写死的话下次改口径又会出现「按钮与货架不一致」。
      const basis = P.currentBasis ? P.currentBasis() : null;
      const hitShare = basis && Number.isFinite(+basis.hit) ? +basis.hit : 0.93;
      const outShare = basis && Number.isFinite(+basis.outRatio) ? +basis.outRatio : 0.01;
      const hit = Math.round(total * hitShare);
      const miss = Math.round(total * (1 - hitShare - outShare));
      const out = total - hit - miss;
      // 输出分项为负说明总额度太小（三项都取整到 0 以下），此时不写
      if (out < 0) { App.flash('总额度太小，拆不出三项', true); return; }
      hitEl.value = hit;
      missEl.value = miss;
      outEl.value = out;
      App.flash('已拆分为 ' + hit + ' / ' + miss + ' / ' + out);
    });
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

    /** 基准未就绪时禁用按钮并显示降级文案（不给错数） */
    function degrade(msg) {
      out.textContent = msg;
      out.classList.remove('is-ok');
      out.classList.add('is-warn');
      btnTok.disabled = true;
      btnPrice.disabled = true;
    }

    /** 刷新只读提示 */
    function refresh() {
      if (!P.ready()) {
        degrade('换算依据未加载，请刷新页面');
        return;
      }
      const fen = U.yuanToFen(priceEl.value);
      const tok = +tokenEl.value || 0;
      if (!fen || !tok) {
        out.textContent = '填好售价与 token 后这里显示实际折扣';
        out.classList.remove('is-warn', 'is-ok');
        return;
      }
      const a = P.analyze(fen, tok);
      if (!a.ready) {
        degrade('换算依据未加载，请刷新页面');
        return;
      }
      // ## 2026-12-06 提示口径改：不再有「目标折扣」
      //
      // 旧提示比对「比按量便宜 X%，本档目标 30%」——那是「包 = 按量价 ×
      // 固定折扣」时代的产物。新模型下额度按**上游成本 × 包倍率**标定，
      // 售价与按量价之间没有固定比例关系，拿折扣当目标会让每个包都报警。
      //
      // 改为比对「按基准公式应给的额度」：偏离超过 5% 才提示，这才是
      // 管理员真正要看的——他填的 token 是否与定价基准一致。
      const want = P.tokensForPrice(fen, mask());
      const pct = (1 - a.ratio) * 100;
      if (want <= 0) {
        degrade('换算依据未加载，请刷新页面');
        return;
      }
      const dev = (tok / want - 1) * 100;
      const off = Math.abs(dev) > 5;
      out.classList.toggle('is-warn', off);
      out.classList.toggle('is-ok', !off);
      out.textContent = '包单价 ¥' + a.perMillion.toFixed(4)
        + '/百万 · 比按量便宜 ' + pct.toFixed(0) + '%'
        + ' · 相对基准额度 ' + (dev >= 0 ? '+' : '') + dev.toFixed(0) + '%'
        + '（基准 ' + (want / 1e4).toFixed(0) + ' 万）';
    }

    btnTok.addEventListener('click', () => {
      const fen = U.yuanToFen(priceEl.value);
      if (!fen) { App.flash('先填售价', true); return; }
      const m = mask();
      if (!m) { App.flash('先勾选解锁档位', true); return; }
      const v = P.tokensForPrice(fen, m);
      if (!v) { degrade('换算依据未加载，请刷新页面'); return; }
      tokenEl.value = v;
      refresh();
    });

    btnPrice.addEventListener('click', () => {
      const tok = +tokenEl.value || 0;
      if (!tok) { App.flash('先填 token 总额度', true); return; }
      const m = mask();
      if (!m) { App.flash('先勾选解锁档位', true); return; }
      const v = P.priceForTokens(tok, m);
      if (!v) { degrade('换算依据未加载，请刷新页面'); return; }
      priceEl.value = v.toFixed(2);
      refresh();
    });

    bindSplitParts();

    // 三个输入都会影响提示：价格、token、档位
    [priceEl, tokenEl].forEach(el => el.addEventListener('input', refresh));
    document.querySelectorAll('#prod-tiers input[type=checkbox]')
      .forEach(cb => cb.addEventListener('change', refresh));

    // 基准价异步到达：先显示降级态，到了再解锁并刷新
    degrade('换算依据加载中……');
    Api.call('/api/admin.php?route=plan_pricing')
      .then(d => {
        if (P.setBasis(d)) {
          btnTok.disabled = false;
          btnPrice.disabled = false;
          refresh();
        } else {
          degrade('换算依据不可用（费率未配置），请先在费率页配价');
        }
      })
      .catch(() => degrade('换算依据加载失败，请刷新页面'));
  }

  return { bind: bind };
})();
