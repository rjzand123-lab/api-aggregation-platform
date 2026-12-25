/* ============================================================
   调试浮层 · 网络（开关探测 / 错误明细 / CSRF）
   ------------------------------------------------------------
   本文件从 debug-overlay.js 拆出（原文件 352 行 > 200 行硬上限）。
   职责：与 /api/admin 的 debug_* 路由通信，把结果写回共享状态。
        渲染在 debug-overlay-render.js，按钮/浮层与事件在 debug-overlay.js。
   数据来源：
     /api/admin?route=debug_status  开关是否开启
     /api/admin?route=debug_log     错误明细（按界面分组）
   加载顺序：本文件须先于 debug-overlay.js。
   ============================================================ */
'use strict';

window.DbgOverlayNet = (function () {
  // 管理端 / 用户端共用同一套调试浮层（2026-12-24）：
  // 按侧栏 data-sidebar 判断当前端，接口前缀跟着走（用户端走 /api/user，
  // 对应 userapi_debug.go 的 debug_status / debug_logic / debug_report）。
  var sidebar = document.querySelector('[data-sidebar]');
  var API = (sidebar && sidebar.getAttribute('data-sidebar') === 'user') ? '/api/user' : '/api/admin';
  // 用户端只有 debug_status / debug_logic / debug_report 三个调试路由，
  // 没有 debug_log / debug_clear_log / version，直接请求会每页刷 404。
  var IS_USER = API === '/api/user';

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
    if (IS_USER) return Promise.resolve();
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

  /** 取一次服务端错误（Promise 形式，供跨页持久化使用；不写 st、不渲染）。 */
  function fetchServer() {
    if (IS_USER) return Promise.resolve([]);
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

  /* 取当前运行的构建身份（2026-12-08）。
     ------------------------------------------------------------
     加这个的理由：用户反复遇到「未知接口」，而根因是服务跑着旧程序——
     页面文件从磁盘读所以立刻是新的，接口清单编在程序里不重启就是旧的。
     以前要判断这一点，得人肉比对进程启动时间与二进制编译时间。

     现在面板顶部直接写一行「程序：… · 状态：…」，一眼就能看出
     「磁盘上的程序被重新编译过、但服务没重启」。 */
  function fetchVersion() {
    if (IS_USER) return Promise.resolve(null);
    return fetch(API + '?route=version', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (j) {
        if (j && j.ok && j.data && j.data.build) {
          st_ver = j.data.build;
          return j.data.build;
        }
        return null;
      })
      .catch(function () { return null; });
  }

  var st_ver = null;

  function versionLine() {
    if (!st_ver) return '';
    var c = st_ver.commit && st_ver.commit !== '未知' ? ' · ' + st_ver.commit : '';
    if (st_ver.stale) {
      return '旧程序：磁盘上的程序在本次启动后被重新编译过，需重启才生效';
    }
    return '程序已是最新' + c;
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
    if (IS_USER) {
      st.serverErrors = [];
      st.render();
      return Promise.resolve();
    }
    return fetch(API + '?route=debug_clear_log', {
      method: 'POST', credentials: 'same-origin', headers: csrfHeaders(st)
    }).then(function () { st.serverErrors = []; st.render(); })
      .catch(function () { st.render(); });
  }

  return { csrfHeaders: csrfHeaders, primeCsrf: primeCsrf, loadServer: loadServer,
           fetchServer: fetchServer, checkEnabled: checkEnabled, clearLog: clearLog,
           fetchVersion: fetchVersion, versionLine: versionLine };
})();
