/* ============================================================
   个人中心公共（user/*.html 各页面共用）
   me（一次性缓存 promise，401 → 跳登录）/ 登出 / 公共渲染助手
   ============================================================ */
'use strict';

const UserCommon = (() => {

  const typeBadge = t => {
    // 索引即 client_keys.key_type 历史兼容值：0初级 1中级 2高级 3通用 4专享 5全权限 6最高(反代)
    // 2026-11-27 更名，数值未变。null = 超级密钥（全权限）；越界值兜底为「未知」。
    const map = [['badge ok', '初级'], ['badge mid', '中级'], ['badge err', '高级'], ['badge on', '通用'], ['badge warn', '最高'], ['badge on', '全权限'], ['badge on', '最高']];
    if (t === null || t === undefined) t = 5;
    const [cls, name] = map[t] || ['badge', '未知'];
    return '<span class="badge ' + cls + '">' + name + '</span>';
  };

  /** 一次性拉取 me，后续页面直接调用 UserCommon.me 得到 promise */
  let _me = null;
  function getMe() {
    if (!_me) {
      _me = Api.request('/api/user.php?route=me', { method: 'GET' }).catch(err => {
        // 401 由 api.js 处理跳转；其他错误也抛出让调用方决定
        _me = Promise.reject(err);
        throw err;
      });
    }
    return _me;
  }

  /**
   * 退出登录
   *
   * ## 为什么必须带 csrf: true（2026-12-08 修「退出没用」）
   *
   * logout 在路由表里不是只读路由，服务端 handleUserAPI 会走 checkCSRF：
   * 没有 X-CSRF-Token 头就回 403，**而且不会删除会话、也不会清 Cookie**。
   *
   * 旧代码正是漏了这个参数：点「退出」→ 403 被下面的 catch 吞掉 →
   * 照样跳 login.html。于是看起来「已经退出了」，实际会话还活着——
   * 按浏览器后退键、或直接打开任何个人中心页面，依然处于登录态。
   * 这就是用户报的「退出功能似乎没用」。
   *
   * 跳转放在 finally：退出接口万一失败（网络断/服务重启），也必须离开
   * 当前页，而不是停在原地让用户以为按钮没反应。
   */
  async function doLogout() {
    try { await Api.call('/api/user.php?route=logout', { method: 'POST', csrf: true }); }
    catch (e) { /* 失败也要跳走：见上 */ }
    finally { window.location.href = 'login.html'; }
  }

  /**
   * 绑定顶栏「退出」按钮（幂等：重复调用不会绑两次）
   *
   * ## 为什么改成自动绑定（2026-12-08）
   *
   * 原先各页面脚本自己调 UserCommon.bindLogout()，而购买商品、订单、
   * 请求日志、文档、条款、隐私这几页**从来没有调用过**——它们的顶栏
   * 明明有「退出」按钮，点了却毫无反应（连跳转都没有）。
   * 按钮存在与否是 HTML 决定的，绑定就不该依赖某个页面脚本想起来调。
   * 现在 DOMContentLoaded 统一绑一次；各页面原有的调用保留且无害。
   */
  let logoutBound = false;
  function bindLogout() {
    if (logoutBound) return;
    const btn = document.getElementById('logout-btn');
    if (!btn) return;
    logoutBound = true;
    btn.addEventListener('click', ev => { ev.preventDefault(); doLogout(); });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', bindLogout);
  } else {
    bindLogout();
  }

  return { getMe, typeBadge, bindLogout, doLogout };
})();