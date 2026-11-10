/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Trae 协议
    职责：用户最关心的一步——「上传文件自动解析出凭据」：
      1) 选桌面端 storage.json（或已导出的 credential.json / models.json
         同目录文件），前端 FormData 上传 → trae_cred_parse 由服务端解密
         dGMF 信封并归一成最小凭据 JSON → 自动写进共享凭据框；
      2) 也支持把文件内容直接粘进文本框解析；
      3) 「获取模型列表」用凭据做只读探测，写回主弹窗模型列表。
    说明：Trae token 是 JWT 且官方不自动续期，过期需重新登录并重新上传。
    安全：不回显 token 原文（只显示账号/用户ID/过期时间），文件不落盘。
    依赖：寄生面板 SourceRelayPanel（source-modal-relay-*.js）、Api.getCsrf
    文件名说明：改版后改日期后缀（不用 ?v=），规避 12h 静态缓存拿不到新 JS。
    ============================================================ */
'use strict';

const RelayTrae = (() => {
  /** 顶部：文件上传 + 粘贴解析 + 状态 */
  const topHtml = () => `
    <p class="hint">在桌面端 Trae 登录后，找到 <b>User/globalStorage/storage.json</b>
      （Windows 在 %APPDATA%\\Trae CN\\，macOS 在 ~/Library/Application Support/Trae CN/），
      上传后由后台自动解密出凭据；也可粘贴已导出的 credential.json。</p>
    <div class="row" style="margin-top:8px;">
      <div>
        <label>Trae 凭据文件</label>
        <input type="file" id="relay-trae-file" accept=".json,.txt,application/json,text/plain"
          style="width:100%;">
      </div>
    </div>
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn primary" id="relay-trae-parse" style="width:100%;">① 上传并解析凭据</button></div>
    </div>
    <label style="margin-top:10px;">或粘贴凭据内容（storage.json / credential.json / dGMF 密文）</label>
    <textarea id="relay-trae-raw" rows="3" autocomplete="off" spellcheck="false"
      placeholder='粘贴文件内容，例如 {"token":"eyJ...","deviceId":"...","appId":"..."}'></textarea>
    <div class="row" style="margin-top:6px;">
      <div><button type="button" class="btn ghost" id="relay-trae-paste" style="width:100%;">解析粘贴内容</button></div>
    </div>
    <p class="hint" style="margin-top:12px;">第 2 步（推荐）：上传 <b>models.json</b> 获取「IDE 里真实显示的模型列表 + 每个模型的思考档位声明」。
      在桌面端跑一次导出脚本 <span class="mono">node scripts/export-trae-plain.mjs --app cn</span>，
      产物在 <span class="mono">~/.dsh/trae-cn/models.json</span>（Windows 在用户目录下 .dsh\\trae-cn\\）。</p>
    <div class="row" style="margin-top:6px;">
      <div>
        <label>models.json</label>
        <input type="file" id="relay-trae-models-file" accept=".json,application/json" style="width:100%;">
      </div>
    </div>
    <div class="row" style="margin-top:8px;">
      <div><button type="button" class="btn primary" id="relay-trae-models-import" style="width:100%;">② 上传 models.json（真实目录+档位）</button></div>
    </div>
    <p class="hint mono" id="relay-trae-tip" style="display:none;word-break:break-all;white-space:pre-wrap;line-height:1.6;"></p>`;

  /** 操作区：积分 / 签到 / 模型列表（含倍率）/ 倍率明细 */
  const opsHtml = () => `
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-trae-credits" style="width:100%;">查询积分</button></div>
      <div><button type="button" class="btn ghost" id="relay-trae-checkin" style="width:100%;">签到</button></div>
    </div>
    <p class="hint" id="relay-trae-bill-tip" style="display:none;"></p>
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-trae-models" style="width:100%;">获取模型列表（含倍率）</button></div>
      <div><button type="button" class="btn ghost" id="relay-trae-rates" style="width:100%;">查看倍率表</button></div>
    </div>`;

  /**
   * @param {object} c
   * @param {Function} c.call         (route, body) => Promise
   * @param {Function} c.currentCred  () => 凭据框内容
   * @param {object}   c.ctx          面板上下文（onModels）
   * @param {Function} c.setCredential (json, tip) => void
   * @param {string}   c.apiBase      后台 API 基址
   */
  function bind(c) {
    const { call, currentCred, ctx, setCredential, apiBase } = c;
    const tipEl = () => document.getElementById('relay-trae-tip');
    const showTip = t => { const el = tipEl(); if (el) { el.style.display = 'block'; el.textContent = t; } };

    /** 把解析结果写进凭据框并给出账号摘要（绝不回显 token） */
    const apply = r => {
      setCredential(r.credential, r.message || 'Trae 凭据已解析，请点弹窗底部「保存」');
      const bits = [];
      if (r.username) bits.push('账号 ' + r.username);
      if (r.userId) bits.push('UID ' + r.userId);
      if (r.hasDeviceId) bits.push('含设备号');
      bits.push(r.expired ? '⚠ token 已过期，请重新登录后重新上传' : 'token 有效');
      showTip('解析成功（' + (r.source || '凭据') + '）：' + bits.join(' · '));
    };

    /** 上传文件：原生 fetch + FormData，CSRF 走 Api.getCsrf（Api.call 会 JSON.stringify，不适用） */
    const parseFile = async () => {
      const inp = document.getElementById('relay-trae-file');
      const btn = document.getElementById('relay-trae-parse');
      const f = inp && inp.files && inp.files[0];
      if (!f) { App.flash('请先选择 Trae 凭据文件（storage.json）', true); return; }
      if (f.size > 8 * 1024 * 1024) { App.flash('文件过大（上限 8MB）', true); return; }
      btn.disabled = true; btn.textContent = '解析中…';
      showTip('正在上传并解密 ' + f.name + ' …');
      try {
        const token = await Api.getCsrf();
        const fd = new FormData();
        fd.append('file', f);
        const resp = await fetch(apiBase + '?route=trae_cred_parse', {
          method: 'POST',
          headers: token ? { 'X-CSRF-Token': token, 'Accept': 'application/json' } : { 'Accept': 'application/json' },
          body: fd,
          credentials: 'same-origin',
        });
        const j = await resp.json().catch(() => ({}));
        if (!resp.ok || !j || j.ok !== true) {
          throw new Error((j && j.error) || ('解析失败（HTTP ' + resp.status + '）'));
        }
        apply(j.data || {});
        if (inp) inp.value = '';
      } catch (e) {
        showTip('解析失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '① 上传并解析凭据';
      }
    };

    /** 解析粘贴内容（走 Api.call 的 JSON 通道） */
    const parsePaste = async () => {
      const ta = document.getElementById('relay-trae-raw');
      const btn = document.getElementById('relay-trae-paste');
      const raw = (ta && ta.value || '').trim();
      if (!raw) { App.flash('请先粘贴凭据内容', true); return; }
      btn.disabled = true; btn.textContent = '解析中…';
      try {
        const r = await call('trae_cred_parse', { raw });
        apply(r);
        if (ta) ta.value = '';
      } catch (e) {
        showTip('解析失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '解析粘贴内容';
      }
    };

    /**
     * 上传 models.json：拿到 IDE 里真实显示的模型 + 每模型档位声明。
     * FormData 上传（Api.call 会 JSON.stringify，不适用），CSRF 走 Api.getCsrf。
     */
    const importModels = async () => {
      const inp = document.getElementById('relay-trae-models-file');
      const btn = document.getElementById('relay-trae-models-import');
      const f = inp && inp.files && inp.files[0];
      if (!f) { App.flash('请先选择 models.json', true); return; }
      if (f.size > 8 * 1024 * 1024) { App.flash('文件过大（上限 8MB）', true); return; }
      btn.disabled = true; btn.textContent = '导入中…';
      showTip('正在解析 ' + f.name + ' …');
      try {
        const token = await Api.getCsrf();
        const fd = new FormData();
        fd.append('file', f);
        const cred = currentCred();
        if (cred) fd.append('credential', cred);
        const resp = await fetch(apiBase + '?route=trae_models_import', {
          method: 'POST',
          headers: token ? { 'X-CSRF-Token': token, 'Accept': 'application/json' } : { 'Accept': 'application/json' },
          body: fd,
          credentials: 'same-origin',
        });
        const j = await resp.json().catch(() => ({}));
        if (!resp.ok || !j || j.ok !== true) {
          throw new Error((j && j.error) || ('导入失败（HTTP ' + resp.status + '）'));
        }
        const d = j.data || {};
        const list = d.models || [];
        if (ctx.onModels) ctx.onModels(list);
        showTip((d.message || '已导入') + '\n函数槽位：' + (d.functions || []).join(' / ')
          + '\n默认槽位：' + (d.defaultFunction || '-') + '；勾选后保存生效');
        if (inp) inp.value = '';
      } catch (e) {
        showTip('导入失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '② 上传 models.json（真实目录+档位）';
      }
    };

    document.getElementById('relay-trae-parse')?.addEventListener('click', parseFile);
    document.getElementById('relay-trae-paste')?.addEventListener('click', parsePaste);
    document.getElementById('relay-trae-models-import')?.addEventListener('click', importModels);

    /** 需要凭据的操作统一前置检查 */
    const billTip = () => document.getElementById('relay-trae-bill-tip');
    const showBill = t => { const el = billTip(); if (el) { el.style.display = 'block'; el.textContent = t; } };
    const needCred = () => {
      const cred = currentCred();
      if (!cred) { App.flash('请先上传并解析 Trae 凭据', true); return null; }
      return cred;
    };

    // 积分/签到/倍率/模型列表四个操作拆到 RelayTraeOps（保持单文件 ≤200 行）
    RelayTraeOps.bind({ call, currentCred, ctx, needCred, showTip, showBill });
  }

  return { topHtml, opsHtml, bind };
})();
