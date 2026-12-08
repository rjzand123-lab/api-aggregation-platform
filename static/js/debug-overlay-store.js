/* ============================================================
   调试浮层 · 跨页保留与显示过滤（debug-overlay-store.js）
   ------------------------------------------------------------
   职责：两块纯存储逻辑，与 DOM/事件无关——
     ① 把报错续进 sessionStorage，换一页时不清空
     ② 记住「显示哪些类别」的勾选（localStorage，长期有效）

   ## 为什么需要 ①（2026-12-08 用户报的问题）

   原话：「某些页面它调试模式里面显示了错误，然后切换到另一个页面，
   调试模式那个内容区居然是空的了」。

   原因很直接：st.localErrors / st.serverErrors 只活在**当前页**的内存里，
   换页就是全新上下文，两个数组都是空的。服务端那部分能再拉（一次网络往返），
   但**前端 JS 报错只存在于被卸载的那一页内存里**，不存下来就永久丢失。

   选 sessionStorage 而不是 localStorage：关掉标签页就该清掉。
   「上次打开时的一堆旧报错」比看不到更误导。

   ## 为什么需要 ②

   原话：「好像每一次都是一堆那个会话头指纹之类的东西显示出来」。
   会话头观测是每次调用写一条，真错误是偶发的——混在一个列表里错误被淹没。
   现在按类别分勾选，会话观测默认不勾。

   这个选择存 localStorage（而不是 sessionStorage）：它是使用偏好，
   不该每开一个标签页就重置一次。
   ============================================================ */
'use strict';

window.DbgOverlayStore = (function () {

  var LS_ERRORS = 'apigw-dbg-errors';
  var LS_MAX = 60;          // 只留最近 60 条：报错风暴时不该把存储塞满
  var LS_FILTERS = 'apigw-dbg-filters';

  /** 默认过滤：只关会话观测（噪声源），其余三类都显示 */
  function defaultFilters() {
    return { logic: true, backend: true, js: true, debug: false };
  }

  /** 读出上一页留下的报错（失败一律返回空，排查工具不能变成故障源） */
  function loadErrors() {
    try {
      var raw = sessionStorage.getItem(LS_ERRORS);
      if (!raw) return { local: [], server: [] };
      var d = JSON.parse(raw);
      return {
        local: Array.isArray(d.local) ? d.local.slice(0, LS_MAX) : [],
        server: Array.isArray(d.server) ? d.server.slice(0, LS_MAX) : []
      };
    } catch (e) { return { local: [], server: [] }; }
  }

  /** 写回（每次渲染后调用：报错发生的时机比「关页面」可靠） */
  function saveErrors(st) {
    try {
      sessionStorage.setItem(LS_ERRORS, JSON.stringify({
        local: (st.localErrors || []).slice(0, LS_MAX),
        server: (st.serverErrors || []).slice(0, LS_MAX)
      }));
    } catch (e) { /* 存储满/被禁用：静默 */ }
  }

  /** 清空两处：内存 + 存储（「清空」按钮要真的清干净） */
  function clearErrors(st) {
    st.localErrors = [];
    st.serverErrors = [];
    try { sessionStorage.removeItem(LS_ERRORS); } catch (e) {}
  }

  /** 读显示过滤（缺项按默认值补，便于以后加新类别） */
  function loadFilters() {
    var def = defaultFilters();
    try {
      var raw = localStorage.getItem(LS_FILTERS);
      if (!raw) return def;
      var d = JSON.parse(raw);
      if (d && typeof d === 'object') {
        Object.keys(def).forEach(function (k) {
          if (typeof d[k] === 'boolean') def[k] = d[k];
        });
      }
    } catch (e) { /* 用默认值 */ }
    return def;
  }

  function saveFilters(f) {
    try { localStorage.setItem(LS_FILTERS, JSON.stringify(f)); } catch (e) {}
  }

  return {
    loadErrors: loadErrors,
    saveErrors: saveErrors,
    clearErrors: clearErrors,
    loadFilters: loadFilters,
    saveFilters: saveFilters
  };
})();
