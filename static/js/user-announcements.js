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
    return window.App && App.esc ? App.esc(s) : String(s || "");
  }

  /** 换行保留：内容按纯文本处理，不解析 HTML */
  function bodyHTML(text) {
    return esc(text).replace(/\n/g, '<br>');
  }

  /** 标记已读（不等待、不报错） */
  function ack(id) {
    if (!window.Api || !Api.call) return;
    Api.call('/api/user.php?route=user_announcement_ack', {
      method: 'POST', body: { id: id }, csrf: true,
    }).catch(() => { /* 失败不重试：下次进页面还会再弹一次 */ });
  }

  /** 弹窗（强制确认） */
  function showModal(a, onDone) {
    const m = levelMeta(a.level);
    const close = App.modal(
      '<div class="modal ance-modal" style="max-width:520px;">'
      + '<h3>' + esc(a.title) + '</h3>'
      + '<p class="ance-meta"><span class="ance-badge ' + m.cls + '">'
      + m.name + '</span></p>'
      + '<div class="ance-body">' + bodyHTML(a.content) + '</div>'
      + '<div class="modal-actions">'
      + '<button type="button" class="btn primary" id="ance-ok">我知道了</button>'
      + '</div></div>'
    );
    const ok = document.getElementById('ance-ok');
    if (ok) {
      ok.addEventListener('click', () => {
        ack(a.id);
        if (typeof close === 'function') close();
        if (typeof onDone === 'function') onDone();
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
    // 强制确认且未读的，按顺序一条条弹
    const needAck = items.filter(x => +x.require_ack === 1 && !x.acked);
    const step = (i) => {
      if (i >= needAck.length) {
        // 弹窗处理完再挂横幅
        items.filter(x => +x.require_ack !== 1).forEach(showBanner);
        return;
      }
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
    if (!window.Api || !Api.call) return;
    if (!window.App || typeof App.modal !== 'function') return;
    Api.call('/api/user.php?route=user_announcements')
      .then(d => {
        items = (d && Array.isArray(d.items)) ? d.items : [];
        render();
      })
      .catch(() => { /* 静默 */ });
  }

  return { load };
})();
