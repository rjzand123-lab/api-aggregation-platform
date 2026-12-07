/* ============================================================
   反代弹窗 · Trae 扫码登录「弹窗模板」
   ------------------------------------------------------------
   职责：只产出扫码登录弹窗的 HTML 字符串（纯函数，无副作用）。
   流程控制留在 source-modal-relay-trae-login.js，便于分别修改。

   占位参数：authUrl（授权链接）、region（当前版本标识）。
   ============================================================ */
'use strict';

const RelayTraeLoginTpl = (() => {
  /** 渲染弹窗 HTML */
  function modal(authUrl, region) {
    return `      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>扫码登录 Trae</h3>
        <p class="modal-sub">三步走：打开授权页 → 完成登录 → 把地址栏的地址粘回下面。</p>

        <div style="margin:14px 0;padding:12px;border-radius:9px;
          border:1px solid var(--line-soft);background:var(--bg-2);">
          <p style="margin:0 0 6px;font-size:var(--fs-1, 11px);font-weight:600;">选择版本</p>
          <select id="trae-login-region" style="width:100%;">
            ${RelayTraeRegion.selectHtml(region)}
          </select>
          <p class="hint" style="margin:6px 0 0;font-size:var(--fs-1, 11px);">
            换版本会重新生成授权链接；账号所在集群不同，选错会换不到 token。</p>
          <p class="hint" id="trae-login-region-warn" style="margin:6px 0 0;font-size:var(--fs-1, 11px);
            ${RelayTraeRegion.warnDisplay(region)}">
            企业版换 token 的请求契约尚未用真实租户账号验证，可能失败。</p>
        </div>

        <div style="margin:14px 0;padding:12px;border-radius:9px;
          border:1px solid var(--line-soft);background:var(--bg-2);">
          <p style="margin:0 0 6px;font-size:var(--fs-1, 11px);font-weight:600;">① 打开授权页</p>
          <a href="${App.esc(authUrl)}" target="_blank" rel="noopener" id="trae-login-open"
             class="btn primary" style="display:block;text-align:center;text-decoration:none;">
            点此打开 Trae 授权页</a>
          <p class="mono" id="trae-login-urltext" style="margin:8px 0 0;font-size:var(--fs-1, 11px);opacity:.6;word-break:break-all;">${App.esc(authUrl)}</p>
        </div>

        <div style="margin:14px 0;padding:12px;border-radius:9px;
          border:1px solid var(--line-soft);background:var(--bg-2);">
          <p style="margin:0 0 6px;font-size:var(--fs-1, 11px);font-weight:600;">② 完成登录后，复制地址栏</p>
          <p class="hint" style="margin:0 0 8px;font-size:var(--fs-1, 11px);">
            登录成功后浏览器会跳到 <span class="mono">127.0.0.1</span> 并显示「无法访问」——
            <b>这是正常的</b>，别关页面，直接复制地址栏里那条完整地址。</p>
          <p style="margin:0 0 8px;font-size:var(--fs-1, 11px);font-weight:600;">③ 粘贴到这里</p>
          <textarea id="trae-login-url" rows="3" autocomplete="off" spellcheck="false"
            placeholder="http://127.0.0.1:34567/authorize?authCodeInfo=..."></textarea>
          <div class="row" style="margin-top:8px;">
            <div><button type="button" class="btn primary" id="trae-login-submit" style="width:100%;">
              完成登录并填入凭据</button></div>
          </div>
        </div>

        <p class="hint" id="trae-login-status" style="margin:0;">也可以等授权成功后自动填入（若浏览器能连上 127.0.0.1）</p>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
        </div>
      </div>`;
  }
  return { modal };
})();
