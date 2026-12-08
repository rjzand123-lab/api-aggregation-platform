/* ============================================================
   用户端 · 定价变更弹窗（user-pricing-notice.js）

   背景（2026-12-08）：四个档位从「同一个价」改为「按档位分别定价」，
   初级不变、中/高/最高上调。这是**涨价**，必须告知——不告知会变成投诉。

   历史（2026-12-06）：上一期讲的是计价基准从纯峰价改为峰谷均价、
   额度上调 33%。那期已过期，正文已换成本期内容；NOTICE_ID 同步换新，
   老用户才会再看到一次（沿用旧 ID 他们已标记已读，永远看不到）。

   ## 为什么弹一次就够

   这是通知不是广告。反复弹会让人厌烦，而它要传达的信息看一遍就懂。
   已读状态存服务端（Redis），换设备也不再弹；页面底部的定价说明卡片
   常驻，随时可重看。

   ## 为什么失败必须静默

   通知是非关键路径。接口挂了、Redis 没配，正确行为是「安静地不弹」，
   而不是弹一个红色错误——那比不通知更让人困惑。

   依赖：window.App（modal/flash）、Api.call
   ============================================================ */
'use strict';

window.PricingNotice = (() => {
  // 本期通知标识。改这里就是新一期通知，旧标记自然失效。
  //
  // 2026-12-08 换成新一期：四档价格分开定价（见下方 bodyHTML）。
  // 换 ID 是必须的——旧 ID 已被老用户标记已读，沿用的话他们看不到
  // 这次调价，而这次是**涨价**（中/高/最高档），不告知会变成投诉。
  const NOTICE_ID = 'pricing-20261208';

  // localStorage 键：Redis 不可用时的兜底，同设备内不重复弹
  const LS_KEY = 'apigw-notice-' + NOTICE_ID;

  /** localStorage 里是否已标记已读（读失败按未读处理） */
  function lsSeen() {
    try {
      return localStorage.getItem(LS_KEY) === '1';
    } catch (e) {
      return false; // 隐私模式下 localStorage 抛异常，当作未读
    }
  }

  /** 标记已读：本地立即写，服务端异步写（不等待、不报错） */
  function markSeen() {
    try { localStorage.setItem(LS_KEY, '1'); } catch (e) { /* 忽略 */ }
    if (typeof Api === 'undefined' || !Api.call) return;
    Api.call('/api/user.php?route=user_notice_seen', {
      method: 'POST',
      body: { notice: NOTICE_ID },
      csrf: true,
    }).catch(() => { /* 服务端失败不影响本地已读 */ });
  }

  /** 弹窗正文（2026-12-08：讲这一期的四档分开定价） */
  function bodyHTML() {
    return '<div class="modal" style="max-width:520px;">'
      + '<h3>额度包价格调整说明</h3>'
      + '<p style="color:var(--ink-dim);font-size:var(--fs-1, 11px);margin-top:8px;">'
      + '四个档位现在<b>分别定价</b>，不再是同一个价。'
      + '初级档价格不变，中/高/最高档相应上调。</p>'
      + '<div style="margin-top:12px;padding:12px 14px;background:var(--bg-2);'
      + 'border:1px solid var(--line-soft);border-radius:8px;font-size:var(--fs-1, 11px);'
      + 'line-height:1.7;color:var(--ink-dim);">'
      + '<p style="margin:0 0 8px;">之前四个档位卖同一个价，于是<b style="color:var(--ink);">'
      + '档位越高越划算</b>（省得更多），大家都买最高档，而最高档的渠道容量最小，'
      + '结果是谁都变慢。</p>'
      + '<p style="margin:0 0 8px;">现在按档位分别定价：<b style="color:var(--ink);">'
      + '档位越高，单价越贵</b>。买最高档的人是确实需要那些模型，'
      + '而不是因为它最便宜——这样每个档位的容量才够用。</p>'
      + '<p style="margin:0 0 8px;">每档的<b style="color:var(--ink);">额度没有减少</b>，'
      + '只是价格分开了。商品卡上现在直接写着折合单价和「比按量省多少」，'
      + '可以直接比。</p>'
      + '<p style="margin:0;">已经买到手的额度包不受影响，按原数量继续使用。</p>'
      + '</div>'
      + '<div class="modal-actions">'
      + '<button type="button" class="btn ghost" id="pnotice-detail">查看完整说明</button>'
      + '<button type="button" class="btn primary" id="pnotice-ok">我知道了</button>'
      + '</div>'
      + '</div>';
  }

  /** 滚动到页面底部的定价说明卡片（不存在则忽略） */
  function scrollToCard() {
    const card = document.querySelector('.pn-card');
    if (card && card.scrollIntoView) {
      card.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  }

  /**
   * 弹窗
   *
   * @param {boolean} remember true = 点按钮后标记已读（首次访问）
   *                           false = 仅查看，不改已读（用户主动重看）
   */
  function open(remember) {
    const close = App.modal(bodyHTML());
    const ok = document.getElementById('pnotice-ok');
    const detail = document.getElementById('pnotice-detail');
    if (ok) {
      ok.addEventListener('click', () => {
        if (remember) markSeen();
        if (typeof close === 'function') close();
      });
    }
    if (detail) {
      detail.addEventListener('click', () => {
        if (remember) markSeen();
        if (typeof close === 'function') close();
        // 等弹窗关闭动画走完再滚动，否则滚到一半被遮罩挡住
        setTimeout(scrollToCard, 120);
      });
    }
  }

  /** 用户主动重看：永远弹，不改已读 */
  function openAgain() { open(false); }

  /**
   * 首次访问检查：未读才弹
   *
   * 判定顺序：localStorage 命中 → 不弹（省一次请求）；否则问服务端。
   * 服务端请求失败时仍弹——通知内容对用户有用，漏掉不如多弹一次。
   */
  function show() {
    if (typeof App === 'undefined' || typeof App.modal !== 'function') return;
    if (lsSeen()) return;
    if (typeof Api === 'undefined' || !Api.call) { open(true); return; }
    Api.call('/api/user.php?route=user_notice_get&notice=' + NOTICE_ID)
      .then(d => { if (!d || !d.seen) open(true); })
      .catch(() => open(true));
  }

  return { show, openAgain, NOTICE_ID };
})();
