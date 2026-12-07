/* ============================================================
   用户端 · 购买前的退款条款确认（user-shop-notice.js）

   只解决一件事：**买额度包之前，让用户把退款规则看进去**。
   规则正文在 user-refund-rules.js（唯一来源），本文件只管「怎么让确认发生」。

   ## 为什么强制 3 秒
   《实施条例》第十九条要求「以显著方式提请注意」，且不得把「不适用无理由退货」
   当成默认同意。一个点开即走的弹窗等于没提示。所以确认按钮在 3 秒内不可用——
   这 3 秒是阅读时间，不是惩罚；按钮上写着还要等几秒，不会让人以为卡住了。

   ## 为什么只强制一次（按版本）
   条款没变就没有重复提示的价值：反复强制会让老用户每次买都多点两下，
   最终养成「闭眼点确定」的习惯，反而削弱提示效果。所以按 VERSION 确认一次，
   之后每次购买仍然常驻「退款规则」入口，随时可回看。

   ## 为什么取消就是不买
   弹窗里点 ✕ / 按 ESC 表示「还没想好」，此时**不能**继续下单——
   否则「未确认」被静默放过，强制提示形同虚设。

   依赖：App.modal / App.esc（common-modal.js）、Api.call（api.js）、
         window.RefundRules、window.ShopNotice 自身
   ============================================================ */
'use strict';

window.ShopNotice = (() => {
  // 确认前的强制阅读时长（毫秒）
  const HOLD_MS = 3000;
  const LS_KEY = 'apigw-refund-ack-' + window.RefundRules.VERSION;

  // 同一时刻只允许有一个确认弹窗（见 showGate 的连点防护）
  let gateOpen = false;

  /** 本地已确认（读失败按未确认处理：宁可多弹一次，不可漏提示） */
  function localAcked() {
    try { return localStorage.getItem(LS_KEY) === '1'; } catch (e) { return false; }
  }

  function markLocal() {
    try { localStorage.setItem(LS_KEY, '1'); } catch (e) { /* 隐私模式忽略 */ }
  }

  /**
   * 留痕：把「谁、何时、哪一版」写进服务端
   *
   * 失败**不阻断购买**——网络抖动不该让用户买不成东西；但必须留控制台痕迹，
   * 否则「确认了却没有记录」会在争议时变成无证据，且没人知道。
   */
  function record(dwellMs, scene) {
    if (typeof Api === 'undefined' || !Api.call) return;
    Api.call('/api/user.php?route=user_notice_ack', {
      method: 'POST',
      body: { notice: window.RefundRules.NOTICE_ID, version: window.RefundRules.VERSION,
              scene: scene || 'shop_buy_quota', dwell_ms: dwellMs },
      csrf: true,
    }).catch(e => {
      if (window.console && console.warn) console.warn('[退款条款] 留痕失败', e);
    });
  }

  /** 焦点限制在弹窗内（Tab 不逃逸），关闭后由调用方恢复 */
  function trapFocus(mask) {
    mask.addEventListener('keydown', ev => {
      if (ev.key !== 'Tab') return;
      const items = mask.querySelectorAll('button, [href], input, textarea, select, [tabindex]:not([tabindex="-1"])');
      if (!items.length) return;
      const first = items[0], last = items[items.length - 1];
      if (ev.shiftKey && document.activeElement === first) { ev.preventDefault(); last.focus(); }
      else if (!ev.shiftKey && document.activeElement === last) { ev.preventDefault(); first.focus(); }
    });
  }

  /** 只读查看完整规则（常驻入口用，不要求确认） */
  function openFull() {
    if (typeof App === 'undefined' || !App.modal) return;
    const close = App.modal('<div class="modal modal-wide"><h3>退款与违规处理规则</h3>'
      + '<p class="modal-sub">版本 ' + window.RefundRules.VERSION + '</p>'
      + '<button type="button" class="modal-close" data-close aria-label="关闭">✕</button>'
      + '<div class="rn-scroll">' + window.RefundRules.fullHTML() + '</div>'
      + '<div class="modal-actions"><button type="button" class="btn primary" data-close>看完了</button></div>'
      + '</div>', false);
    const box = close && close.root ? close.root.querySelector('.modal-close') : null;
    if (box) box.focus();
    return close;
  }

  /**
   * 要求确认；同意后执行 onAllow
   *
   * @param {string}   scene   场景标识（写进留痕，便于区分购买/续费）
   * @param {Function} onAllow 同意后的继续动作
   */
  function requireConsent(scene, onAllow) {
    const proceed = () => { if (typeof onAllow === 'function') onAllow(); };
    if (typeof App === 'undefined' || !App.modal) { proceed(); return; }
    if (localAcked()) { proceed(); return; }

    // 本机没确认过，先问服务端：可能是在另一台设备/另一个浏览器里确认过。
    //
    // 这段查询失败一律按「未确认」继续走弹窗——宁可多弹一次，也不可漏提示
    // （漏提示的后果是条款对其不成立，见本文件头的法律依据）。
    if (typeof Api !== 'undefined' && Api.call) {
      Api.call('/api/user.php?route=user_notice_ack_get&notice=' + window.RefundRules.NOTICE_ID)
        .then(d => {
          if (d && d.version === window.RefundRules.VERSION) { markLocal(); proceed(); return; }
          showGate(scene, onAllow);
        })
        .catch(() => showGate(scene, onAllow));
      return;
    }
    showGate(scene, onAllow);
  }

  /**
   * 真正弹出 3 秒确认（requireConsent 判完「确实没确认过」才走到这里）
   *
   * 单独一个函数而不是内联：上面那段要先发一次请求再决定弹不弹，
   * 内联会让 requireConsent 变成 70 行，也难看出「判定」与「弹窗」是两件事。
   */
  function showGate(scene, onAllow) {
    const proceed = () => { if (typeof onAllow === 'function') onAllow(); };
    if (typeof App === 'undefined' || !App.modal) { proceed(); return; }

    // 连点防护：确认弹窗开着的时候再点购买，不能再叠一个。
    //
    // 不加这道闸的表现：用户点两下就叠出两个弹窗，关掉上面那个下面还在，
    // 表现为「关不掉」——而购买的按钮此时并没有被禁用（确认是前置条件，
    // 还没进入下单流程，禁用按钮的时机在下单那一步）。
    if (gateOpen) return;
    gateOpen = true;

    const started = Date.now();
    let left = Math.ceil(HOLD_MS / 1000);
    let timer = null;
    let done = false;

    // backdropClose=false：点空白不关闭，只能按 ✕ 或按钮决定
    const close = App.modal('<div class="modal"><h3>购买前请确认退款规则</h3>'
      + '<p class="modal-sub">额度包 · 版本 ' + window.RefundRules.VERSION
      + ' · <a href="#" class="rn-more" id="rn-more">查看完整内容</a></p>'
      + '<button type="button" class="modal-close" data-close aria-label="取消购买">✕</button>'
      + window.RefundRules.summaryHTML()
      + '<div class="modal-actions">'
      + '<button type="button" class="btn ghost" data-close>暂不购买</button>'
      + '<button type="button" class="btn primary" id="rn-agree" disabled>请先阅读（' + left + '）</button>'
      + '</div></div>', false, () => { if (timer) clearInterval(timer); gateOpen = false; });

    const agree = document.getElementById('rn-agree');
    const more = document.getElementById('rn-more');
    if (more) {
      more.addEventListener('click', ev => { ev.preventDefault(); openFull(); });
    }
    if (agree) {
      agree.focus();
      timer = setInterval(() => {
        left -= 1;
        if (left > 0) { agree.textContent = '请先阅读（' + left + '）'; return; }
        clearInterval(timer); timer = null;
        agree.disabled = false;
        agree.textContent = '我已阅读并同意，继续购买';
      }, 1000);
      agree.addEventListener('click', () => {
        if (done || agree.disabled) return;
        done = true;
        markLocal();
        record(Date.now() - started, scene);
        if (typeof close === 'function') close();
        proceed();
      });
    }
    if (close && close.root) trapFocus(close.root);
  }

  return { requireConsent, openFull };
})();
