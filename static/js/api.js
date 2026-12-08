/* ============================================================
   API聚合网站 · API 客户端（fetch 封装：自动 CSRF 头 / 统一错误）
   依赖：common.js（App.esc / App.flash）
   ============================================================ */
'use strict';

const Api = (() => {

  let csrfToken = null;

  /**
   * 当前页面属于管理端还是用户端。
   * 管理后台目录名可自由修改（admin/ 改名即换入口），因此不能用 /admin 路径硬编码判断：
   * 优先读侧栏占位 [data-sidebar]（admin 页为 "admin"，user 页为 "user"）；
   * 无侧栏的独立页（登录/注册等）按路径兜底——用户端固定在 /user 下，其余按后台处理。
   */
  function isAdminPage() {
    const host = document.querySelector('[data-sidebar]');
    if (host) return host.getAttribute('data-sidebar') === 'admin';
    return !/^\/user(?:\/|$)/.test(window.location.pathname);
  }

  /** 获取 CSRF token（会话内缓存；自动匹配管理端/用户端会话，两端 token 不通用） */
  async function getCsrf() {
    if (csrfToken) return csrfToken;
    const url = isAdminPage() ? '/api/admin.php?route=csrf' : '/api/user.php?route=csrf';
    const r = await fetch(url);
    const j = await r.json().catch(() => ({}));
    if (j && j.data && j.data.token) csrfToken = j.data.token;
    return csrfToken;
  }

  /**
   * 通用请求
   * @param url    接口地址（如 /api/user.php?route=me）
   * @param opts   { method, body(对象), csrf(bool 是否带CSRF头) }
   * @returns data 成功返回 {ok:true,data} 的 data；失败抛 Error（message 为后端错误）
   */
  async function request(url, opts = {}) {
    const { method = 'GET', body = null, csrf = false } = opts;
    const headers = { 'Accept': 'application/json' };
    if (body) headers['Content-Type'] = 'application/json';
    if (csrf) {
      const token = await getCsrf();
      if (token) headers['X-CSRF-Token'] = token;
    }
    const resp = await fetch(url, {
      method,
      headers,
      body: body ? JSON.stringify(body) : undefined,
      credentials: 'same-origin',
    });
    let j = null;
    try { j = await resp.json(); } catch (e) { /* 非 JSON 响应 */ }
    if (!resp.ok || !j || j.ok !== true) {
      // 后端错误既可能是字符串，也可能是对象（如全局 500 处理器返回
      // {error:{message,type,code}}）。直接把对象丢进 new Error() 会变成
      // "[object Object]"，用户完全看不懂，所以这里统一抽成可读文本。
      const raw = (j && j.error) ? j.error : null;
      let msg;
      if (typeof raw === 'string' && raw !== '') {
        msg = raw;
      } else if (raw && typeof raw === 'object') {
        msg = String(raw.message || raw.error || raw.code || '') || ('请求失败（HTTP ' + resp.status + '）');
        if (raw.type && raw.type !== 'internal_server_error') {
          msg += '（' + raw.type + '）';
        }
      } else {
        msg = '请求失败（HTTP ' + resp.status + '）';
      }
      /* 「未知接口」自解释（2026-12-08）
         ------------------------------------------------------------
         用户反复被这句话困扰：「为什么老是会出现未知接口这种报错啊？
         是你代码写的还不够完善吗？」

         真实原因通常是**服务还在跑旧的程序**：页面文件直接从磁盘读，所以新
         页面立刻能看到；而接口清单编在程序里，不重启就永远是旧的。于是症状
         特别迷惑——「页面是新的，接口说未知」。

         后端已经把构建身份放在响应头里，这里把它翻成一句人话接在报错后面，
         免得每次都要人肉比对进程启动时间。 */
      if (resp.status === 404 && msg.indexOf('未知接口') === 0) {
        const stale = resp.headers.get('X-Build-Stale');
        const bt = resp.headers.get('X-Build-Time') || '';
        if (stale === '1') {
          msg += '——程序还是旧的（这次编译于 ' + bt +
            '，但服务没重启），在宝塔面板重启一下这个项目就好了。';
        } else {
          msg += '——程序是新的，说明这个功能确实没接上，需要修代码。';
        }
      }
      if (resp.status === 401) {
        // 会话失效：跳到当前所在端的登录页（相对路径，跟随后台目录名，无需感知目录）
        const p = window.location.pathname;
        if (!/\/login\.html$/i.test(p)) {
          window.location.href = 'login.html';
        }
      }
      // 调试开关打开时后端会附 debug:{at,raw,stack}。
      // 早期这里把整个响应体丢掉，只剩一句「查询失败」，管理员开了调试
      // 依然看不到文件:行号和堆栈——等于开关白开。这里挂到 Error 上供上层展示。
      const err = new Error(msg);
      if (j && j.debug) err.debug = j.debug;
      err.status = resp.status;

      /* 送一份给调试面板（2026-12-08）。
         ------------------------------------------------------------
         用户的抱怨：「未知接口这种报错我在调试那里根本就看不见」。

         根因是采集缺口：面板只监听 window.onerror / unhandledrejection，
         而接口错误是在这里 throw 出去的，随后被调用方的 try/catch 接住。
         **被接住的异常不会触发任何全局钩子**，所以这类错误从来没进过面板。

         而接口报错是最常见的错误类型——「未知接口」「未登录」全属于它。
         显式上报是唯一可靠的方式（不靠钩子猜）。

         上报失败一律静默：排查工具不能变成新的故障源。 */
      try {
        if (window.DbgOverlay && window.DbgOverlay.reportApiError) {
          window.DbgOverlay.reportApiError({
            status: resp.status,
            msg: msg,
            raw: (j ? JSON.stringify(j).slice(0, 800) : ''),
            action: (function () {
              try { return new URL(url, location.href).searchParams.get('route') || 'api'; }
              catch (e) { return 'api'; }
            })()
          });
        }
      } catch (e) { /* 静默 */ }

      throw err;
    }
    return j.data ?? {};
  }

  /** 封装一层：错误弹提示 */
  async function call(url, opts = {}, silent = false) {
    try {
      return await request(url, opts);
    } catch (e) {
      // 带 debug 详情时不在这里弹轻提示：调用方（AdminCommon.apiErr）
      // 会用详情弹窗展示，两处都弹会连出两条重复提示。
      if (!silent && !e.debug) App.flash(e.message, true);
      throw e;
    }
  }

  return { request, call, getCsrf };
})();
