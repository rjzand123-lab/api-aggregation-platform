/* ============================================================
   个人中心公共（user/*.html 各页面共用）
   me（一次性缓存 promise，401 → 跳登录）/ 登出 / 公共渲染助手
   ============================================================ */
'use strict';

const UserCommon = (() => {

  const typeBadge = t => {
    // 索引即 client_keys.key_type 历史兼容值：0初级 1中级 2高级 3通用 4专享 5全权限 6最高(反代)
    // 2026-11-27 更名，数值未变。null = 超级密钥（全权限）；越界值兜底为「未知」。
    const map = [['badge ok', '初级'], ['badge mid', '中级'], ['badge err', '高级'], ['badge on', '通用'], ['badge warn', '专享'], ['badge on', '全权限'], ['badge on', '最高']];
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

  async function bindLogout() {
    const btn = document.getElementById('logout-btn');
    if (!btn) return;
    btn.addEventListener('click', async ev => {
      ev.preventDefault();
      try { await Api.call('/api/user.php?route=logout', { method: 'POST' }); } catch (e) {}
      window.location.href = 'login.html';
    });
  }

  return { getMe, typeBadge, bindLogout };
})();