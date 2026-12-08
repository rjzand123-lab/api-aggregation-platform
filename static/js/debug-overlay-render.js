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
  /* 错误分类：面板顶部「显示哪些」的复选框据此渲染
     kind 与过滤逻辑必须一一对应，否则会出现「勾了却看不到」。 */
  var KINDS = [
    { k: 'logic', name: '逻辑异常', note: '接口成功但功能未生效' },
    { k: 'backend', name: '后端错误', note: '4xx / 5xx' },
    { k: 'js', name: '前端 JS 报错', note: '浏览器里抛的' },
    { k: 'debug', name: '会话观测', note: '每次调用都写，默认不显示' }
  ];

  /** 一条记录属于哪一类（与 KINDS 的 k 对应） */
  function kindOf(e) {
    if (typeof e.action === 'string' && e.action.indexOf('js:') === 0) return 'js';
    if (e.level === 'LOGIC') return 'logic';
    if (e.level === 'DEBUG' || e.level === 'INFO') return 'debug';
    return 'backend';
  }

  /** 按当前勾选过滤（st.filters 缺项时按 true 处理，向后兼容） */
  function keep(st, e) {
    var f = st.filters || {};
    var k = kindOf(e);
    return f[k] !== false;
  }

  function filterBar(st) {
    var f = st.filters || {};
    return '<div class="dbg-filters">' +
      '<span class="dbg-filters-t">显示：</span>' +
      KINDS.map(function (x) {
        var on = f[x.k] !== false;
        return '<label class="dbg-chk' + (on ? ' on' : '') + '" title="' + esc(x.note) + '">' +
          '<input type="checkbox" data-kind="' + x.k + '"' + (on ? ' checked' : '') + '>' +
          esc(x.name) + '</label>';
      }).join('') +
      '</div>';
  }

  function render(st) {
    // 计数只算「真错误」：会话观测是噪声，不该让徽标长期挂数字
    var real = st.localErrors.length + st.serverErrors.filter(function (e) {
      return kindOf(e) !== 'debug';
    }).length;
    st.countEl.textContent = real;
    st.dotEl.className = 'dbg-dot' + (real === 0 ? '' : (real >= 5 ? ' err' : ' warn'));
    st.subEl.textContent = st.enabled ? '已开启' : '未开启';
    if (!st.open) return;

    // 程序版本一行（2026-12-08）：用户反复被「未知接口」困扰，
    // 而根因通常是服务跑着旧程序。写在这里，一眼就能看见。
    var vline = '';
    try {
      if (window.DbgOverlayNet && window.DbgOverlayNet.versionLine) {
        var vt = window.DbgOverlayNet.versionLine();
        if (vt) {
          var bad = vt.indexOf('旧程序') === 0;
          vline = '<div class="dbg-ver' + (bad ? ' bad' : '') + '">' + esc(vt) + '</div>';
        }
      }
    } catch (e) { /* 排查工具自己不能出错 */ }

    var html = vline + filterBar(st);
    // 过滤后再分组
    var localKept = st.localErrors.filter(function (e) { return keep(st, e); });
    var serverKept = st.serverErrors.filter(function (e) { return keep(st, e); });
    // 逻辑错误（LOGIC）单独成组并排在前面：
    // 这类「200 但功能没生效」的故障最隐蔽，也是最容易让人误以为
    // 「功能就是没有」的原因，所以优先展示。
    // 前端 JS 报错：本页内存里的 + 服务端留存的（action 以 js: 开头，
    // 见 debug-overlay.js 的 reportError 与后端 debuglog_client.go）。
    // 合并展示的理由：用户刷新页面后本页内存清空，但服务端还留着——
    // 分开两个区会让人以为「刷新后报错就没了」。
    var jsRemote = serverKept.filter(function (e) {
      return typeof e.action === 'string' && e.action.indexOf('js:') === 0;
    });
    var logicErrors = serverKept.filter(function (e) {
      return e.level === 'LOGIC' && !(typeof e.action === 'string' && e.action.indexOf('js:') === 0);
    });
    var realErrors = serverKept.filter(function (e) {
      return e.level !== 'LOGIC' && e.level !== 'DEBUG' && e.level !== 'INFO' &&
        !(typeof e.action === 'string' && e.action.indexOf('js:') === 0);
    });
    // 会话观测单独成组：默认不勾，需要时再点开
    var debugErrors = serverKept.filter(function (e) {
      return e.level === 'DEBUG' || e.level === 'INFO';
    });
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
    if (debugErrors.length) {
      html += '<div class="dbg-sec">会话观测（' + debugErrors.length + '）</div>';
      debugErrors.forEach(function (e) { html += renderItem(e, false); });
    }
    var jsTotal = localKept.length + jsRemote.length;
    if (jsTotal) {
      html += '<div class="dbg-sec">前端 JS 报错（' + jsTotal + '）</div>';
      localKept.forEach(function (e) { html += renderItem(e, true); });
      // 服务端留存的排在本页实时的后面：同一页里两边可能都有，先看刚发生的
      jsRemote.forEach(function (e) { html += renderItem(e, true); });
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

  return { esc: esc, renderItem: renderItem, render: render, kindOf: kindOf, KINDS: KINDS };
})();
