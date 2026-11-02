/* ============================================================
   管理后台公共（admin/*.html 各页面共用）
   会话校验 / 登出 / 公共渲染助手
   ============================================================ */
'use strict';

const AdminCommon = (() => {

  const badge = (ok) => ok ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>';
  const tierBadge = t => {
    const map = [['badge ok', '免费'], ['badge mid', '中等'], ['badge err', '高级'], ['badge warn', '付费']];
    const [cls, name] = map[t] || map[0];
    return '<span class="badge ' + cls + '">' + name + '</span>';
  };
  const keyTypeBadge = t => {
    if (t === null || t === undefined) return '<span class="badge on">全权限</span>';
    const map = [['badge ok', '免费'], ['badge mid', '中等'], ['badge err', '高级'], ['badge on', '通用'], ['badge warn', '付费'], ['badge on', '全权限']];
    const [cls, name] = map[t] || map[0];
    return '<span class="badge ' + cls + '">' + name + '</span>';
  };

  async function apiErr(e) { App.flash(e.message, true); }

  /** 校验管理员会话（401 → Api 自动跳登录页）；成功返回 true */
  async function requireLogin() {
    try {
      await Api.call('/api/admin.php?route=me', {}, true);
      return true;
    } catch (e) {
      return false; // Api 已处理跳转
    }
  }

  function bindLogout() {
    const btn = document.getElementById('logout-btn');
    if (btn) btn.addEventListener('click', async ev => {
      ev.preventDefault();
      try { await Api.call('/api/admin.php?route=logout', { method: 'POST' }); } catch (e) {}
      window.location.href = 'login.html';
    });
  }

  return { badge, tierBadge, keyTypeBadge, apiErr, requireLogin, bindLogout };
})();
