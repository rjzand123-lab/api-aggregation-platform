/* ============================================================
   用户端 · 站内公告（user-announcements.js）

   两种展示方式，由 require_ack 决定：

     require_ack=1 → 弹窗，必须点「我知道了」才不再出现
     require_ack=0 → 页面顶部横幅，可关闭，下次进页面还会显示

   ## 为什么这样分

   强制确认是「不看到会出事」的信息（服务条款变更、计费规则调整）；
   普通通知是「看到更好」的信息（活动、维护预告）。前者挡视线是应该的，
   后者挡视线会让人烦。

   ## 一次只显示一条

   多条同时弹会互相遮挡，用户只会全部点掉而不读。按
   important > warn > info 排序，先给最要紧的那条；点掉后如果还有
   未确认的强制公告，再弹下一条。

   依赖：window.App（modal/esc/flash）、Api.call
   ============================================================ */
'use strict';

window.UserAnnouncements = (() => {
  // 已拉取到的公告列表（本次页面生命周期内复用，避免重复请求）
  let items = [];
  // 已渲染过横幅的 id，防止重复插入
  const shownBanner = new Set();

  /** 级别 → 中文名与样式类 */
  function levelMeta(level) {
    switch (level) {
      case 'important': return { name: '重要', cls: 'is-important' };
      case 'warn':      return { name: '警告', cls: 'is-warn' };
      default:          return { name: '通知', cls: 'is-info' };
    }
  }

  /** 转义（内容来自管理员，仍要转义：防的是粘贴进来的 HTML 破坏页面） */
  function esc(s) {
    // App 是顶层 const，不挂 window；必须 typeof 判断裸标识符
    return typeof App !== 'undefined' && App.esc ? App.esc(s) : String(s || "");
  }

  /** 正文渲染：支持 **加粗** 与 ==高亮==，转义后再替换标记（见 announce-format.js） */
  function bodyHTML(text) {
    if (window.AnnounceFormat) return window.AnnounceFormat.toHTML(text);
    return esc(text).replace(/\n/g, '<br>');
  }

  /** 标记已读（不等待、不报错） */
  function ack(id) {
    if (typeof Api === 'undefined' || !Api.call) return;
    Api.call('/api/user.php?route=user_announcement_ack', {
      method: 'POST', body: { id: id }, csrf: true,
    }).catch(() => { /* 失败不重试：下次进页面还会再弹一次 */ });
  }

  /**
   * 弹窗
   *
   * require_ack=1 → 必须点「我知道了」（遮罩不响应关闭）
   * require_ack=0 → 点遮罩也能关，但**同样算已读**
   *
   * 后者为什么也算已读：弹窗已经把标题和正文展示在屏幕中央了，
   * 用户关掉就说明他看到了。若关掉不算已读，下次登录还会再弹同一条，
   * 那就变成骚扰而非告知。
   */
  function showModal(a, onDone) {
    const m = levelMeta(a.level);
    const close = App.modal(
      '<div class="modal ance-modal" style="max-width:520px;">'
      + '<h3>' + esc(a.title) + '</h3>'
      + '<p class="ance-meta"><span class="ance-badge ' + m.cls + '">'
      + m.name + '</span></p>'
      + '<div class="ance-body af-body">' + bodyHTML(a.content) + '</div>'
      + '<div class="modal-actions">'
      + '<button type="button" class="btn primary" id="ance-ok">我知道了</button>'
      + '</div></div>',
      // 参数：backdropClose（能否点遮罩关闭）、onClose（关闭回调）
      //
      // require_ack=1 → 不允许点遮罩，必须点按钮
      // require_ack=0 → 允许点遮罩，且关闭时也算已读
      +a.require_ack !== 1,
      () => {
        // 关闭回调（含点按钮、点遮罩、点 ×）：只要弹过就算已读。
        // 幂等由 common-modal.js 的 closed 标志保证，不会重复调 ack。
        ack(a.id);
        if (typeof onDone === 'function') onDone();
      }
    );
    // 按钮只负责关闭；标已读与推进下一条统一由上面的 onClose 回调做，
    // 否则点按钮会走两遍（按钮回调 + onClose），ack 被调两次。
    const ok = document.getElementById('ance-ok');
    if (ok) {
      ok.addEventListener('click', () => {
        if (typeof close === 'function') close();
      });
    }
  }

  /** 顶部横幅（普通通知） */
  function showBanner(a) {
    if (shownBanner.has(a.id)) return;
    const m = levelMeta(a.level);
    const host = document.querySelector('.container') || document.body;
    if (!host) return;
    const el = document.createElement('div');
    el.className = 'ance-banner ' + m.cls;
    el.innerHTML = '<div class="ance-banner-main">'
      + '<b>' + esc(a.title) + '</b>'
      + '<span class="ance-banner-text">' + bodyHTML(a.content) + '</span>'
      + '</div>'
      + '<button type="button" class="ance-banner-close" aria-label="关闭">×</button>';
    host.insertBefore(el, host.firstChild);
    el.querySelector('.ance-banner-close').addEventListener('click', () => {
      el.remove();
    });
    shownBanner.add(a.id);
  }

  /**
   * 依次展示：先强制确认的弹窗（一次一条），再普通横幅
   *
   * 为什么要串行而不是一次性全弹：多条弹窗会互相遮挡，
   * 用户只会全部点掉而不读。
   */
  function render() {
    // **所有未读公告都弹窗**（2026-12-06 改口径）。
    //
    // 原设计：只有 require_ack=1 的弹窗，其余挂顶部横幅。
    // 实测问题：require_ack=0 的公告用户可能根本没注意到横幅，
    // 事后说「不知道你们改了」——告知义务就没尽到。
    //
    // 现在：未读就弹，不论 require_ack。点「我知道了」即标已读，
    // 下次登录不再弹。这样「发过的每条公告，用户至少被明确告知一次」。
    //
    // require_ack 仍然有用，但语义收窄为「是否必须点按钮」：
    //   1 → 遮罩不可关闭，必须点「我知道了」
    //   0 → 点遮罩也能关（但仍算已读，因为弹窗已经展示了内容）
    const needAck = items.filter(x => !x.acked);
    const step = (i) => {
      if (i >= needAck.length) return;
      showModal(needAck[i], () => step(i + 1));
    };
    step(0);
  }

  /**
   * 拉取并展示
   *
   * 任何失败都静默：公告不是关键路径，弹红色错误比不显示更糟。
   */
  function load() {
    if (typeof Api === 'undefined' || !Api.call) return;
    if (typeof App === 'undefined' || typeof App.modal !== 'function') return;
    Api.call('/api/user.php?route=user_announcements')
      .then(d => {
        items = (d && Array.isArray(d.items)) ? d.items : [];
        render();
      })
      .catch(() => { /* 静默 */ });
  }

  return { load };
})();
