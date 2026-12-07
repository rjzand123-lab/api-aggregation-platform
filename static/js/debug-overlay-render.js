/* ============================================================
   调试浮层 · 渲染（错误条目 + 分组列表）
   ------------------------------------------------------------
   本文件从 debug-overlay.js 拆出（原文件 352 行 > 200 行硬上限）。
   职责：把前端 JS 报错 / 后端 4xx-5xx 记录渲染成面板 HTML。
        状态与交互在 debug-overlay.js，取数在 debug-overlay-net.js。
   约定：本模块不持有状态，全部经 state 参数传入（由 debug-overlay.js 维护）。
   加载顺序：本文件须先于 debug-overlay.js。
   ============================================================ */
'use strict';

window.DbgOverlayRender = (function () {

  /* 转义：本模块加载面最广，两种环境都要能用——
     · yqapi/index.html、yqapi/panel.html 只有调试浮层脚本，没有 common.js，
       这两页由 base-util.js 提供 BaseUtil.esc；
     · 其余 13 个后台页都加载了 common.js，用 App.esc。
     两处实现逐字等价（同一张转义表），见 base-util.js 文件头说明。 */
  function esc(s) {
    return window.BaseUtil ? BaseUtil.esc(s) : App.esc(s);
  }

  function renderItem(e, isClient) {
    var cls = (e.status && e.status >= 500) || e.level === 'PANIC' ? '' : ' warn';
    return '<div class="dbg-item' + cls + '">' +
      '<div class="h">' +
      '<span class="t">' + esc(e.time || '') + '</span>' +
      '<span class="scr">' + esc(e.screen || 'unknown') + '</span>' +
      (e.action ? '<span class="act">' + esc(e.action) + '</span>' : '') +
      (e.status ? '<span class="st">' + esc(e.status) + '</span>' : '') +
      (isClient ? '<span class="st">JS</span>' : '') +
      '</div>' +
      '<div class="m">' + esc(e.msg || '') + '</div>' +
      (e.raw ? '<div class="raw">原始：' + esc(e.raw) + '</div>' : '') +
      (e.stack ? '<div class="raw">' + esc(String(e.stack).slice(0, 1200)) + '</div>' : '') +
      '</div>';
  }

  /**
   * 渲染计数徽标与（打开时的）明细列表。
   * @param {object} st 共享状态：enabled/open/localErrors/serverErrors/countEl/dotEl/subEl/bodyEl
   */
  function render(st) {
    var total = st.localErrors.length + st.serverErrors.length;
    st.countEl.textContent = total;
    st.dotEl.className = 'dbg-dot' + (total === 0 ? '' : (total >= 5 ? ' err' : ' warn'));
    st.subEl.textContent = st.enabled ? '已开启' : '未开启';
    if (!st.open) return;

    var html = '';
    // 逻辑错误（LOGIC）单独成组并排在前面：
    // 这类「200 但功能没生效」的故障最隐蔽，也是最容易让人误以为
    // 「功能就是没有」的原因，所以优先展示。
    var logicErrors = st.serverErrors.filter(function (e) { return e.level === 'LOGIC'; });
    var realErrors = st.serverErrors.filter(function (e) { return e.level !== 'LOGIC'; });
    if (logicErrors.length) {
      html += '<div class="dbg-sec">逻辑异常（接口成功但功能未生效，' + logicErrors.length + '）</div>';
      logicErrors.forEach(function (e) { html += renderItem(e, false); });
    }
    var byScreen = {};
    realErrors.forEach(function (e) {
      var k = e.screen || 'unknown';
      (byScreen[k] || (byScreen[k] = [])).push(e);
    });
    var screens = Object.keys(byScreen).sort();
    if (screens.length) {
      html += '<div class="dbg-sec">后端错误</div>';
      screens.forEach(function (k) {
        html += '<div class="dbg-grp">▸ ' + esc(k) + '（' + byScreen[k].length + '）</div>';
        byScreen[k].forEach(function (e) { html += renderItem(e, false); });
      });
    }
    if (st.localErrors.length) {
      html += '<div class="dbg-sec">前端 JS 报错（' + st.localErrors.length + '）</div>';
      st.localErrors.forEach(function (e) { html += renderItem(e, true); });
    }
    if (!html) {
      html = '<div class="dbg-empty">' +
        (st.enabled
          ? '暂无异常。面板已开启：记录 4xx/5xx、panic，以及「接口 200 但功能未生效」的逻辑异常。'
          : '调试未开启，仅显示本页 JS 报错。') +
        '</div>';
    }
    st.bodyEl.innerHTML = html;
  }

  return { esc: esc, renderItem: renderItem, render: render };
})();
