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
