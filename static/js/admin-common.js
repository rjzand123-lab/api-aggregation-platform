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

  // 错误提示：调试开关打开时，把后端附带的 debug 详情（文件:行号 / 原因 / 堆栈）
  // 一并显示出来。否则管理员只能看到「查询失败」这种收敛文案，开了调试也白开。
  async function apiErr(e) {
    const base = (e && e.message) ? e.message : String(e || '未知错误');
    const dbg = e && e.debug;
    if (!dbg) { App.flash(base, true); return; }
    const parts = [];
    if (dbg.raw) parts.push('原因：' + dbg.raw);
    if (dbg.at) parts.push('位置：' + dbg.at);
    if (dbg.stack) parts.push('堆栈：\n' + String(dbg.stack).split('\n').slice(0, 8).join('\n'));
    showErrModal(base, parts.join('\n\n'));
  }

  // showErrModal 错误详情弹窗（纯文本展示，不解析 HTML）
  function showErrModal(title, detail) {
    if (typeof App.modal !== 'function') {
      App.flash(title + (detail ? '｜' + detail : ''), true);
      return;
    }
    App.modal(`
      <div class="modal" style="max-width:640px;">
        <button class="modal-close" data-close>×</button>
        <h3>${App.esc(title)}</h3>
        <p class="modal-sub">调试模式已开启，以下为原始错误信息（生产环境默认不显示）</p>
        <pre style="white-space:pre-wrap;word-break:break-all;max-height:46vh;overflow:auto;font-size:12px;line-height:1.5;">${App.esc(detail || '')}</pre>
        <div class="modal-actions"><button class="btn primary" data-close>知道了</button></div>
      </div>`);
  }

  /** 校验管理员会话（401 → Api 自动跳登录页）；成功返回 true
   *
   *  失败时不再让调用方静默 return —— 那会让页面永远停在「加载中…」，
   *  管理员看到一片空白、控制台又没有报错，完全无从定位。
   *  这里统一在 #app-view 里渲染一条可操作的提示。
   */
  async function requireLogin() {
    try {
      await Api.call('/api/admin.php?route=me', {}, true);
      return true;
    } catch (e) {
      // 401 时 Api 已经跳转登录页，无需再渲染提示
      if (e && e.status === 401) return false;
      const v = document.getElementById('app-view');
      if (v) {
        v.innerHTML = '<div class="card" style="padding:22px;">'
          + '<b>无法加载本页数据</b>'
          + '<p style="margin:10px 0 0;font-size:13px;color:var(--ink-dim);">'
          + App.esc((e && e.message) || '登录态校验失败') + '</p>'
          + '<p style="margin:14px 0 0;"><a class="btn primary" href="login.html">去登录</a></p>'
          + '</div>';
      }
      return false;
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

  return { badge, tierBadge, keyTypeBadge, apiErr, showErrModal, requireLogin, bindLogout };
})();
