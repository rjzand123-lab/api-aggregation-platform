/* ============================================================
   反代弹窗 · Trae 扫码登录「版本选择」
   ------------------------------------------------------------
   职责：给扫码登录弹窗提供版本下拉框（国内版 / 国际版 / 企业版），
         并在切换时重新向后端发起登录、刷新授权链接。

   为什么需要（2026-11-26）：扫码登录原先只支持国内版，因为后端把授权页
   和换 token 端点写死成 CN。三个版本其实各有自己的端点（实测）：
     · 国内版  授权页 www.trae.cn，换 token api.trae.cn
     · 国际版  授权页 www.trae.ai，换 token growsg-normal.trae.ai
     · 企业版  授权页 console.enterprise.trae.cn，换 token 走**旧版**路径
   选错版本会换不到 token（端点不同，不是参数不同）。

   与主文件的分工：主文件管弹窗骨架/轮询/回填，本文件只管版本这一件事。
   ============================================================ */
'use strict';

const RelayTraeRegion = (() => {
  /** 版本标识 → 展示名（顺序即下拉框顺序） */
  const LABELS = {
    cn: 'Trae 国内版（默认）',
    ai: 'Trae 国际版（trae.ai）',
    enterprise: 'Trae 企业版（需企业租户账号）',
  };

  /** 归一为合法版本标识，未知一律 cn */
  function normalize(v) {
    return LABELS[v] ? v : 'cn';
  }

  /** 渲染下拉框 HTML */
  function selectHtml(current) {
    const cur = normalize(current);
    return Object.entries(LABELS).map(([k, v]) =>
      `<option value="${k}"${k === cur ? ' selected' : ''}>${App.esc(v)}</option>`
    ).join('');
  }

  /** 企业版提示条：未用真实租户账号验证过，必须让管理员看见 */
  function warnDisplay(region) {
    return normalize(region) === 'enterprise' ? '' : 'display:none;';
  }

  /**
   * 绑定切换事件。
   *
   * 切换时重新调 trae_login_start 拿新 state/authUrl：不同版本的中间态
   * （PKCE verifier + 私钥）各自独立，不能复用旧的，否则换 token 会失败。
   *
   * @param {object} o
   * @param {Function} o.call      (route, body) => Promise
   * @param {number}   o.sourceId  源 id
   * @param {Function} o.getRegion  () => 当前版本
   * @param {Function} o.setRegion  (region) => void 切换成功后回写
   * @param {Function} o.setStatus  (text, isErr) => void
   */
  function bind(c) {
    const sel = document.getElementById('trae-login-region');
    if (!sel) return;
    sel.addEventListener('change', async () => {
      const next = normalize(sel.value);
      if (next === c.getRegion()) return;
      sel.disabled = true;
      c.setStatus('正在切换版本…', false);
      try {
        const d = await c.call('trae_login_start', {
          source_id: +c.sourceId || 0,
          region: next,
        });
        if (!d || !d.authUrl || !d.state) throw new Error('后端未返回授权链接');
        c.setRegion(next, d);
        const warn = document.getElementById('trae-login-region-warn');
        if (warn) warn.style.display = normalize(next) === 'enterprise' ? '' : 'none';
        const ta = document.getElementById('trae-login-url');
        if (ta) ta.value = '';
        c.setStatus('已切换版本，请重新打开授权页登录', false);
      } catch (e) {
        c.setStatus('切换版本失败：' + (e.message || e), true);
        sel.value = c.getRegion();
      } finally {
        sel.disabled = false;
      }
    });
  }

  return { LABELS, normalize, selectHtml, warnDisplay, bind };
})();
