/* 用户端 · 通知中心铃铛（user-notice-bell.js）
   顶栏注入铃铛，点开是列表（标题+摘要），点某条才看详情。
   未读 = 没点开过详情的条数，点开即标已读，红点随阅读递减。 */
'use strict';

window.NoticeBell = (() => {
  let open = false;   // 面板是否已展开
  let items = [];     // 最近一次拉到的数据
  let unread = 0;

  function esc(s) {
    // App 是顶层 const，不挂 window；必须 typeof 判断裸标识符
    return typeof App !== 'undefined' && App.esc ? App.esc(s) : String(s || "");
  }

  /** 级别 → 中文名与样式类 */
  function levelMeta(level) {
    switch (level) {
      case 'important': return { name: '重要', cls: 'is-important' };
      case 'warn':      return { name: '警告', cls: 'is-warn' };
      default:          return { name: '通知', cls: 'is-info' };
    }
  }

  /** 摘要：剥掉 ** == 标记再截断，否则用户看到一堆星号 */
  function summary(text, n) {
    if (window.AnnounceFormat) return window.AnnounceFormat.plain(text, n);
    const f = String(text || '').replace(/\*\*|==/g, '').replace(/\s+/g, ' ').trim();
    return f.length > n ? f.slice(0, n) + '…' : f;
  }

  /** 时间：只显示日期，同年省略年份 */
  function dateText(v) {
    if (!v) return '';
    const s = String(v).slice(0, 10);
    return s.slice(0, 4) === String(new Date().getFullYear()) ? s.slice(5) : s;
  }

  /** 单条列表项 */
  function itemHTML(a) {
    const m = levelMeta(a.level);
    return '<button type="button" class="nb-item' + (a.acked ? '' : ' is-unread') + '"'
      + ' data-id="' + (+a.id) + '">'
      + '<span class="nb-dot ' + m.cls + '"></span>'
      + '<span class="nb-item-main">'
      + '<span class="nb-item-title">' + esc(a.title) + '</span>'
      + '<span class="nb-item-sub">' + esc(summary(a.content, 60)) + '</span>'
      + '</span>'
      + '<span class="nb-item-date">' + esc(dateText(a.created_at)) + '</span>'
      + '</button>';
  }

  /** 面板 HTML */
  function panelHTML() {
    const body = items.length ? items.map(itemHTML).join('') : '<div class="nb-empty">暂时没有通知</div>';
    return '<div class="nb-panel">'
      + '<div class="nb-head">'
      + '<b>通知</b>'
      + (unread ? '<span class="nb-unread">' + unread + ' 条未读</span>' : '')
      + '</div>'
      + '<div class="nb-list">' + body + '</div>'
      + '</div>';
  }

  /** 详情正文：支持 **加粗** / ==高亮==；无解析器时退回纯文本 */
  function detailBody(text) {
    return window.AnnounceFormat ? window.AnnounceFormat.toHTML(text) : esc(text).replace(/\n/g, '<br>');
  }

  /** 详情弹窗 */
  function showDetail(a) {
    const m = levelMeta(a.level);
    const close = App.modal(
      '<div class="modal nb-detail" style="max-width:560px;">'
      + '<h3>' + esc(a.title) + '</h3>'
      + '<p class="nb-detail-meta">'
      + '<span class="nb-level ' + m.cls + '">' + m.name + '</span>'
      + '<span class="nb-detail-date">' + esc(String(a.created_at || '').slice(0, 16)) + '</span>'
      + '</p>'
      + '<div class="nb-detail-body af-body">' + detailBody(a.content) + '</div>'
      + '<div class="modal-actions">'
      + '<button type="button" class="btn primary" id="nb-detail-ok">知道了</button>'
      + '</div></div>'
    );
    const ok = document.getElementById('nb-detail-ok');
    if (ok) ok.addEventListener('click', () => { if (typeof close === 'function') close(); });
  }

  /** 标记已读并刷新红点（已读的不重复请求） */
  function ack(id) {
    const a = items.find(x => +x.id === +id);
    if (a && a.acked) return;
    if (a) a.acked = true;
    unread = Math.max(0, unread - 1);
    paintBadge();
    if (typeof Api === 'undefined' || !Api.call) return;
    Api.call('/api/user.php?route=user_announcement_ack', {
      method: 'POST', body: { id: +id }, csrf: true,
    }).catch(() => { /* 失败下次进页面还会显示未读 */ });
  }

  /** 更新铃铛红点 */
  function paintBadge() {
    const bell = document.getElementById('notice-bell');
    if (!bell) return;
    const dot = bell.querySelector('.nb-badge');
    if (!dot) return;
    if (unread > 0) {
      dot.textContent = unread > 99 ? '99+' : String(unread);
      dot.style.display = '';
    } else dot.style.display = 'none';
  }

  /** 关闭面板 */
  function closePanel() {
    const p = document.querySelector('.nb-panel');
    if (p) p.remove();
    open = false;
  }


  /** 展开/收起面板 */
  function togglePanel() {
    if (open) { closePanel(); return; }
    const bell = document.getElementById('notice-bell');
    if (!bell) return;
    const wrap = document.createElement('div');
    wrap.innerHTML = panelHTML();
    const panel = wrap.firstChild;
    bell.parentElement.style.position = 'relative';
    bell.parentElement.appendChild(panel);
    open = true;
    // 点列表项 → 详情 + 标已读
    panel.querySelectorAll('.nb-item').forEach(el => {
      el.addEventListener('click', ev => {
        ev.stopPropagation();
        const id = +el.dataset.id;
        const a = items.find(x => +x.id === id);
        if (!a) return;
        closePanel();
        showDetail(a);
        ack(id);
      });
    });
    // 点面板外关闭：延到本轮事件结束再挂，否则打开它的那次点击会立即触发
    setTimeout(() => document.addEventListener('click', onOutside, { once: true }), 0);
  }

  /** 点面板外关闭 */
  function onOutside(ev) {
    if (!(ev.target.closest && ev.target.closest('.nb-panel'))) closePanel();
  }

  /** 调试日志：只在打开诊断时输出 */
  function dbg(msg, extra) {
    if (window.__noticeDebug) console.info('[notice] ' + msg, extra === undefined ? '' : extra);
  }

  /** 拉数据（失败在调试模式下暴露，否则「空列表」无从判断原因） */
  function load() {
    if (typeof Api === 'undefined' || !Api.call) return dbg('load 时 Api 未就绪');
    Api.call('/api/user.php?route=user_announcement_history')
      .then(d => {
        items = (d && Array.isArray(d.items)) ? d.items : [];
        unread = (d && typeof d.unread === 'number') ? d.unread : 0;
        paintBadge();
      })
      .catch(e => { if (window.__noticeDebug) console.error('[notice] 拉取失败', e); });
  }

  /** 注入铃铛按钮（插在主题切换按钮前） */
  function boot() {
    const host = document.querySelector('.maintop-right');
    if (window.__noticeDebug) console.info('[notice] boot；host=', !!host);
    if (!host || document.getElementById('notice-bell')) return;
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.id = 'notice-bell';
    btn.className = 'notice-bell';
    btn.setAttribute('aria-label', '通知');
    btn.title = '通知';
    btn.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true">'
      + '<path d="M18 8a6 6 0 1 0-12 0c0 7-3 9-3 9h18s-3-2-3-9"/>'
      + '<path d="M13.7 21a2 2 0 0 1-3.4 0"/></svg>'
      + '<span class="nb-badge" style="display:none;"></span>';
    btn.addEventListener('click', ev => { ev.stopPropagation(); togglePanel(); });
    host.insertBefore(btn, host.firstChild);
    // 等 Api 就绪再拉（动态插入时 api.js 可能还没执行完）
    if (typeof Theme !== 'undefined' && Theme.waitApi) Theme.waitApi(load);
    else load();
  }

  // 不绑 DOMContentLoaded：本脚本由 common-theme.js 动态插入，该事件可能已触发过
  return { load, boot };
})();
