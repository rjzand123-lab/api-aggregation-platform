/* ============================================================
   管理后台 · 代理设置（admin/proxy.html）· 异步轮询
   职责：订阅更新时间戳轮询、mihomo 运行状态轮询（flag -> cron 异步生效）。
   关联：admin-proxy-20261110.js 把本模块的两个方法挂到 window.ProxyLoad，
        轮询成功后会调用 window.ProxyLoad.load() 重新渲染。
   ============================================================ */
'use strict';

(function () {
  window.ProxyPoll = {
    pollSubUpdated: async (beforeTs) => {
      for (let i = 0; i < 18; i++) {
        await new Promise(r => setTimeout(r, 10000));
        try {
          const p = await Api.call('/api/admin.php?route=proxy_get');
          const now = p.sub_updated?.[0];
          if (now && now !== beforeTs) {
            window._proxyData = p;
            App.flash('订阅更新完成');
            window.ProxyLoad.load();
            return;
          }
        } catch (e) { /* 轮询中的瞬时失败忽略，下一轮重试 */ }
      }
      App.flash('订阅更新仍在后台处理，请稍后刷新查看');
    },
    // 轮询 mihomo 运行状态直到达到期望值（start→true / stop→false），每 5s 一次，最多等 2 分钟
    pollRunning: async (expectRunning) => {
      for (let i = 0; i < 24; i++) {
        await new Promise(r => setTimeout(r, 5000));
        try {
          const p = await Api.call('/api/admin.php?route=proxy_get');
          if (!!p.mihomo_running === expectRunning) {
            window._proxyData = p;
            App.flash(expectRunning ? 'mihomo 已启动' : 'mihomo 已停止');
            window.ProxyLoad.load();
            return;
          }
        } catch (e) { /* 忽略瞬时失败 */ }
      }
      App.flash('mihomo 状态变更较慢，请稍后刷新查看');
    }
  };
})();
