/* ============================================================
   自定义额度包 · 表单事件绑定（user-shop-custom-quota-bind.js）

   从 user-shop-custom-quota.js 拆出（2026-12-08）：那边 248 行，超 240
   死线。拆的依据是职责——本文件只管「点了之后做什么」（事件、按钮状态、
   焦点），那边只管「一块表单长什么样」（HTML 结构）与「这次填的数值多少」
   （evaluate）。

   ## 为什么必须每次重绘都重绑

   面板切换 TAB 时整块 innerHTML 被替换，旧的 DOM 与监听器一起消失。
   不重绑的表现是「切一次 TAB 之后按钮点了没反应」——而这个 bug 不会报错，
   只会被用户当成「页面卡了」。

   ## 为什么版本切换要重算当前输入

   切了「均衡版」数字没变，用户会以为均衡版没生效，然后去问客服。
   所以切版本时保留已填的数、立刻重算显示——只重算，不清空。
   ============================================================ */
'use strict';

window.UserShopCustomQuotaBind = (() => {
  const W = window.WalletCtx;

  /**
   * 绑定整块表单
   *
   * @param {object} S 宿主模块的接口
   *   { getCtx, getMode, setMode, getVersion, setVersion,
   *     getMask, evaluate, maskName, onPaid }
   */
  function bind(S) {
    // 退款说明下方的引导入口：点了滚到下方表单并聚焦输入框，用户不用自己找。
    const guide = document.getElementById('shop-custom-guide');
    if (guide) {
      guide.addEventListener('click', ev => {
        ev.preventDefault();
        const el = document.getElementById('sqc-input');
        if (el) {
          el.scrollIntoView({ behavior: 'smooth', block: 'center' });
          el.focus();
        }
      });
    }
    const box = document.getElementById('sqc');
    if (!box || !S.getCtx()) return;
    const input = document.getElementById('sqc-input');
    const btn = document.getElementById('sqc-submit');
    const hint = document.getElementById('sqc-hint');
    const affix = document.getElementById('sqc-affix');
    if (!input || !btn || !hint || !affix) return;

    const ctx = S.getCtx();

    /** 按当前模式重置提示与占位（切方向、切版本后调用） */
    function reset() {
      const mode = S.getMode();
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
    }
    reset();

    /** 把一次 evaluate 的结果写进提示区 */
    function paint(r) {
      if (r.err) {
        hint.dataset.err = '1';
        hint.classList.add('is-err');
        hint.textContent = r.err;
        return;
      }
      hint.dataset.err = '0';
      hint.classList.remove('is-err');
      // text 含 <b>，由宿主模块自己拼（没有外部字符串进来），可安全用 innerHTML
      if (r.text) hint.innerHTML = r.text;
    }

    // 方向切换：立即生效（分段控件语义，见 ui-design/controls.md）
    box.querySelectorAll('[data-sqc-mode]').forEach(b => {
      b.addEventListener('click', () => {
        if (b.dataset.sqcMode === S.getMode()) return;
        S.setMode(b.dataset.sqcMode);
        box.querySelectorAll('[data-sqc-mode]').forEach(x => {
          x.classList.toggle('is-on', x.dataset.sqcMode === S.getMode());
        });
        reset();
        input.focus();
      });
    });

    // 版本切换：保留已填的数，只重算显示（清空等于让用户重填一遍）
    box.querySelectorAll('[data-sqc-ver]').forEach(b => {
      b.addEventListener('click', () => {
        const next = b.dataset.sqcVer;
        if (next === S.getVersion()) return;
        S.setVersion(next);
        box.querySelectorAll('[data-sqc-ver]').forEach(x => {
          x.classList.toggle('is-on', x.dataset.sqcVer === next);
        });
        if (input.value.trim() !== '') paint(S.evaluate(input.value));
      });
    });

    // 输入即换算：这是本模块的全部价值，不做「点一下才算」
    input.addEventListener('input', () => paint(S.evaluate(input.value)));
    input.addEventListener('keydown', ev => {
      if (ev.key === 'Enter') { ev.preventDefault(); btn.click(); }
    });

    btn.addEventListener('click', () => {
      if (btn.disabled) return;
      const r = S.evaluate(input.value);
      if (r.err || !r.payload) {
        hint.dataset.err = '1';
        hint.classList.add('is-err');
        hint.textContent = r.err || '请填写金额或额度';
        input.focus();
        return;
      }
      if (!window.ShopPayCreate || !window.ShopPayCreate.runCustom) {
        // 见 user-shop-buy.js 同处注释：window.App 恒为 undefined
        if (App.quietErr) {
          App.quietErr(new Error('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试'));
        }
        return;
      }
      const mask = S.getMask();
      // 标题带版本：支付方式弹窗与账单上都只有这一行字，不标版本用户
      // 事后对不上「我买的是多的那个还是少的那个」。
      // 谷价版用「（谷价版）」：与后端 customQuotaSubject 同一组字
      // （那里也按 PlanVersionLabel 拼），避免前端另写一个字面量。
      const verLabel = S.getVersion() === '0' ? '（谷价版）'
        : (S.getVersion() === '50' ? '（均衡版）' : '');
      const p = Object.assign({
        tier: mask,
        name: '自定义额度包·' + S.maskName(mask) + verLabel,
      }, r.payload);
      window.ShopPayCreate.runCustom(btn, p, S.onPaid);
    });
  }

  return { bind: bind };
})();
