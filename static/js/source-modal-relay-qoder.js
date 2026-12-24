/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Qoder（阿里 Qoder CN）
   职责：Qoder 渠道的面板主体——区域选择 / PAT 登录 / 网页授权 / 拉模型。
   凭据：PAT 交换或网页授权后得到 jobToken JSON，写回共享凭据框。
   依赖：common.js（App.esc）、api.js；调用方提供 call / setCredential / ctx。
   ============================================================ */
'use strict';

window.RelayQoder = (() => {
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));
  // 各区域创建 PAT 的官方控制台页面（下拉切换区域时同步更新）
  const PAT_URLS = {
    china: 'https://qoder.com.cn/account/integrations',
    global: 'https://qoder.com/account/integrations',
  };
  let cfg = null; // { call, setCredential, ctx, currentCred }
  let oauthTimer = null;

  /** 面板主体：区域 + PAT 输入 + 操作按钮 + 状态行 */
  function topHtml() {
    return `
      <div class="relay-creds">
        <label>服务区域</label>
        <select id="relay-qoder-region">
          <option value="china" selected>国内版（qoder.com.cn）</option>
          <option value="global">国际版（qoder.sh）</option>
        </select>
        <label style="margin-top:8px;">个人访问令牌（PAT）</label>
        <textarea id="relay-qoder-pat" rows="3" autocomplete="off" spellcheck="false"
          placeholder="pt- 开头的个人访问令牌"></textarea>
        <p class="hint">在 Qoder 控制台生成 PAT（pt- 开头）：<a id="relay-qoder-pat-url" href="${PAT_URLS.china}" target="_blank" rel="noopener">${PAT_URLS.china}</a>。也可以点「网页授权」，在浏览器里选账号授权。</p>
        <div class="row">
          <div><button type="button" class="btn primary" id="relay-qoder-pat-btn" style="width:100%;">PAT 登录</button></div>
          <div><button type="button" class="btn ghost" id="relay-qoder-oauth-btn" style="width:100%;">网页授权</button></div>
        </div>
        <div class="row" style="margin-top:6px;">
          <div><button type="button" class="btn ghost" id="relay-qoder-models-btn" style="width:100%;">获取模型目录</button></div>
        </div>
        <p class="hint" id="relay-qoder-tip">未登录</p>
      </div>`;
  }

  const opsHtml = () => '';

  function tip(msg, isErr) {
    const el = document.getElementById('relay-qoder-tip');
    if (el) {
      el.textContent = msg;
      el.style.color = isErr ? 'var(--red, #e5534b)' : '';
    }
    // 失败提示统一进调试面板（逻辑异常组）：即便请求本身成功、只是前端判定
    // 后显示的失败原因，也要能在调试模式里看到，而不是只闪一句文字。
    if (isErr) {
      try {
        if (window.DbgOverlay && typeof window.DbgOverlay.reportLogic === 'function') {
          window.DbgOverlay.reportLogic(String(msg || ''), '', 'qoder-panel');
        }
      } catch (e) { /* 静默 */ }
    }
  }

  function region() {
    const el = document.getElementById('relay-qoder-region');
    return el ? String(el.value || 'china') : 'china';
  }

  /** 把「去哪里拿 PAT」的链接同步成当前区域（国内版 / 国际版） */
  function syncPatUrl() {
    const a = document.getElementById('relay-qoder-pat-url');
    if (!a) return;
    const u = PAT_URLS[region()] || PAT_URLS.china;
    a.href = u;
    a.textContent = u;
  }

  function patValue() {
    const el = document.getElementById('relay-qoder-pat');
    return el ? String(el.value || '').trim() : '';
  }

  /** PAT 登录：交换 jobToken 凭据并写回共享凭据框 */
  async function patLogin() {
    const pat = patValue();
    if (pat === '') { tip('请先填写 PAT', true); return; }
    const btn = document.getElementById('relay-qoder-pat-btn');
    if (btn) btn.disabled = true;
    try {
      const r = await cfg.call('qoder_pat_login', { pat, region: region() });
      if (r && r.credential) {
        cfg.setCredential(r.credential, 'PAT 登录成功，保存后生效（token 会自动续期）');
        tip('登录成功，UID ' + String(r.uid || ''));
      } else {
        tip('登录失败：' + ((r && r.error) || '上游未返回凭据'), true);
      }
    } catch (e) {
      tip('登录失败：' + (e && e.message ? e.message : '请求异常'), true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  function stopOAuth() {
    if (oauthTimer) { clearInterval(oauthTimer); oauthTimer = null; }
  }

  /** 网页授权：begin 打开链接，poll 轮询直到拿到凭据 */
  async function oauthBegin() {
    stopOAuth();
    const btn = document.getElementById('relay-qoder-oauth-btn');
    if (btn) btn.disabled = true;
    try {
      const r = await cfg.call('qoder_oauth_begin', { region: region() });
      if (!r || !r.url || !r.state) {
        tip('发起授权失败：' + ((r && r.error) || '上游未返回授权地址'), true);
        return;
      }
      window.open(r.url, '_blank', 'noopener');
      tip('已打开授权页面，请完成登录授权（等待中…）');
      const state = r.state;
      let left = 100;
      oauthTimer = setInterval(async () => {
        if (--left <= 0) { stopOAuth(); tip('授权超时，请重新发起', true); return; }
        try {
          const p = await cfg.call('qoder_oauth_poll', { state });
          if (p && p.pending === false && p.credential) {
            stopOAuth();
            cfg.setCredential(p.credential, '网页授权成功，保存后生效（token 会自动续期）');
            tip('授权成功，UID ' + String(p.uid || ''));
          }
        } catch (e) { /* 轮询失败继续等 */ }
      }, 1500);
    } catch (e) {
      tip('发起授权失败：' + (e && e.message ? e.message : '请求异常'), true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /** 拉模型目录并写入模型列表 */
  async function fetchModels() {
    const btn = document.getElementById('relay-qoder-models-btn');
    if (btn) btn.disabled = true;
    try {
      const cred = cfg.currentCred ? cfg.currentCred() : '';
      const r = await cfg.call('qoder_probe', { credential: cred });
      if (r && Array.isArray(r.models) && r.models.length) {
        if (cfg.ctx && typeof cfg.ctx.onModels === 'function') cfg.ctx.onModels(r.models);
        else if (cfg.ctx && typeof cfg.ctx.mergeModels === 'function') cfg.ctx.mergeModels(r.models);
        tip('已拉取 ' + r.models.length + ' 个模型');
      } else {
        tip('获取模型失败：' + ((r && r.error) || '上游未返回模型'), true);
      }
    } catch (e) {
      tip('获取模型失败：' + (e && e.message ? e.message : '请求异常'), true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  function bind(options) {
    cfg = options || {};
    stopOAuth();
    document.getElementById('relay-qoder-pat-btn')?.addEventListener('click', patLogin);
    document.getElementById('relay-qoder-oauth-btn')?.addEventListener('click', oauthBegin);
    document.getElementById('relay-qoder-models-btn')?.addEventListener('click', fetchModels);
    document.getElementById('relay-qoder-region')?.addEventListener('change', syncPatUrl);
    syncPatUrl();
  }

  return { topHtml, opsHtml, bind, meta: () => ({ probeRoute: 'qoder_probe' }) };
})();
