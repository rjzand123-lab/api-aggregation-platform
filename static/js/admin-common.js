/* ============================================================
   管理后台公共（admin/*.html 各页面共用）
   会话校验 / 登出 / 公共渲染助手
   ============================================================ */
'use strict';

const AdminCommon = (() => {

  const badge = (ok) => ok ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>';
  // 档位徽标（api_sources.tier）。文案与后端 app.TierName 逐字一致：
  // 0初级 1中级 2高级 3最高。2026-12-03 起反代不再是第五档，
  // 源档位只有 0..3；历史值 4 按 3 显示（迁移会改写存量数据）。
  const tierBadge = t => {
    const map = [['badge ok', '初级'], ['badge mid', '中级'], ['badge err', '高级'], ['badge warn', '最高']];
    const [cls, name] = map[t] || map[3];
    return '<span class="badge ' + cls + '">' + name + '</span>';
  };
  // 密钥类型徽标（client_keys.key_type 历史兼容值）。新数据走 KeyTiers.describe，
  // 这里只负责「无 tier 掩码的旧行 / 反代密钥」的回退显示。
  const keyTypeBadge = t => {
    if (t === null || t === undefined) return '<span class="badge on">全权限</span>';
    const map = [['badge ok', '初级'], ['badge mid', '中级'], ['badge err', '高级'], ['badge on', '通用'], ['badge warn', '最高'], ['badge on', '全权限'], ['badge on', '最高']];
    const [cls, name] = map[t] || map[0];
    return '<span class="badge ' + cls + '">' + name + '</span>';
  };

  // 错误提示：调试开关打开时，把后端附带的 debug 详情（文件:行号 / 原因 / 堆栈）
  // 一并显示出来。否则管理员只能看到「查询失败」这种收敛文案，开了调试也白开。
  /**
   * 统一错误处理：区分「接口报错」与「渲染阶段报错」。
   *
   * 为什么必须区分：常见写法 `Api.call(...).then(渲染).catch(apiErr)`
   * 会把**渲染函数内部的编程错误**（读 undefined 属性、字段名写错）
   * 也送进这里。这类错误不是接口失败，后端 debug 字段根本没有，
   * 于是只弹一句「Cannot read properties of undefined」——
   * 界面空白 + 无堆栈，是最难定位的一类故障。
   *
   * 判定依据：接口错误由 Api.request 抛出并带 status；渲染错误没有 status。
   * 渲染错误走 App.flash + console.error 双通道（控制台保留完整堆栈）。
   */
  async function apiErr(e) {
    const base = (e && e.message) ? e.message : String(e || '未知错误');
    const dbg = e && e.debug;
    const isRenderErr = !(e && (e.status || dbg));
    if (isRenderErr) {
      // 渲染/逻辑错误：没有后端调试信息可展示，但堆栈要留在控制台
      console.error('[渲染错误] ' + base, e);
      App.flash('页面渲染出错：' + base + '（详见浏览器控制台）', true);
      return;
    }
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
        <pre style="white-space:pre-wrap;word-break:break-all;max-height:46vh;overflow:auto;font-size:var(--fs-1, 11px);line-height:1.5;">${App.esc(detail || '')}</pre>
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
          + '<p style="margin:10px 0 0;font-size:var(--fs-1, 11px);color:var(--ink-dim);">'
          + App.esc((e && e.message) || '登录态校验失败') + '</p>'
          + '<p style="margin:14px 0 0;"><a class="btn primary" href="login.html">去登录</a></p>'
          + '</div>';
      }
      return false;
    }
  }

  /**
   * 绑定顶栏「退出」按钮
   *
   * ## csrf: true 不能漏（2026-12-08，与用户端同一个缺陷）
   *
   * logout 不是只读路由，服务端会校验 X-CSRF-Token。漏了它请求就是 403，
   * 会话不会被销毁——旧代码把错误吞掉后照样跳登录页，看起来退出了，
   * 实际 Cookie 还有效，按后退键仍在后台里。
   */
  let logoutBound = false;
  function bindLogout() {
    if (logoutBound) return;
    const btn = document.getElementById('logout-btn');
    if (!btn) return;
    logoutBound = true;
    btn.addEventListener('click', async ev => {
      ev.preventDefault();
      try { await Api.call('/api/admin.php?route=logout', { method: 'POST', csrf: true }); }
      catch (e) { /* 失败也跳走，不留在一个退不掉的页面里 */ }
      window.location.href = 'login.html';
    });
  }

  return { badge, tierBadge, keyTypeBadge, apiErr, showErrModal, requireLogin, bindLogout };
})();
