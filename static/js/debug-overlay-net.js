/* ============================================================
   调试浮层 · 网络（开关探测 / 错误明细 / CSRF）
   ------------------------------------------------------------
   本文件从 debug-overlay.js 拆出（原文件 352 行 > 200 行硬上限）。
   职责：与 /api/admin.php 的 debug_* 路由通信，把结果写回共享状态。
        渲染在 debug-overlay-render.js，按钮/浮层与事件在 debug-overlay.js。
   数据来源：
     /api/admin.php?route=debug_status  开关是否开启
     /api/admin.php?route=debug_log     错误明细（按界面分组）
   加载顺序：本文件须先于 debug-overlay.js。
   ============================================================ */
'use strict';

window.DbgOverlayNet = (function () {
  var API = '/api/admin.php';

  function csrfHeaders(st) {
    return st.csrf
      ? { 'X-CSRF-Token': st.csrf, 'Content-Type': 'application/json' }
      : { 'Content-Type': 'application/json' };
  }

  function primeCsrf(st) {
    return fetch(API + '?route=csrf', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) { if (j && j.data && j.data.token) st.csrf = j.data.token; })
      .catch(function () {});
  }

  function loadServer(st) {
    return fetch(API + '?route=debug_log&limit=200', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) {
        if (j && j.ok && j.data && Array.isArray(j.data.entries)) {
          // 登录态探测（me/csrf 的 401）是正常行为，过滤掉
          st.serverErrors = j.data.entries.filter(function (e) {
            return !(e.status === 401 && (e.action === 'me' || e.action === 'csrf' || !e.action));
          });
          st.render();
        }
      })
      .catch(function () {});
  }

  /**
   * 取一次服务端错误（Promise 形式，供跨页持久化使用）
   *
   * 与 loadServer 的区别：它写进 st 并触发渲染（面板开着时用），
   * 本函数只返回数据（页面刚加载时往 localStorage 里续）。
   */
  function fetchServer() {
    return fetch(API + '?route=debug_log&limit=200', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) {
        if (j && j.ok && j.data && Array.isArray(j.data.entries)) {
          return j.data.entries.filter(function (e) {
            return !(e.status === 401 && (e.action === 'me' || e.action === 'csrf' || !e.action));
          });
        }
        return [];
      })
      .catch(function () { return []; });
  }

  function checkEnabled(st) {
    return fetch(API + '?route=debug_status', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) {
        st.enabled = !!(j && j.ok && j.data && +j.data.enabled === 1);
        // 未开启调试时隐藏按钮：顶栏只保留与当前状态相关的入口
        st.btn.style.display = st.enabled ? '' : 'none';
        if (st.enabled) loadServer(st);
        st.render();
        return st.enabled;
      })
      .catch(function () { st.btn.style.display = 'none'; return false; });
  }

  /** 清空服务端日志（同时清本地 JS 报错列表与跨页存储） */
  function clearLog(st) {
    // 本地与存储一起清：只清内存的话，换一页又会从 sessionStorage 续回来，
    // 用户会以为「清空按钮没生效」。
    window.DbgOverlayStore.clearErrors(st);
    return fetch(API + '?route=debug_clear_log', {
      method: 'POST', credentials: 'same-origin', headers: csrfHeaders(st)
    }).then(function () { st.serverErrors = []; st.render(); })
      .catch(function () { st.render(); });
  }

  return { csrfHeaders: csrfHeaders, primeCsrf: primeCsrf, loadServer: loadServer,
           fetchServer: fetchServer, checkEnabled: checkEnabled, clearLog: clearLog };
})();
