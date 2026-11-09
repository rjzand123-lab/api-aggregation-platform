/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Qoder 协议
   职责：Qoder 渠道只需要的两件事——
     1) PAT 登录：POST qoder_pat_login {pat} → 返回 credential 写进凭据框；
        界面不回显 token（只提示「凭据已生成，保存后自动续期」），
        输入框用完即清，PAT 不留在页面里。
     2) 获取模型列表：POST qoder_probe {credential} → 交给主弹窗的模型
        合并函数（与 WorkBuddy「获取模型列表」同一条写入路径）。
   隐藏的 WorkBuddy 专用控件（区域/积分/签到/档位实测）由宿面板按协议
   不渲染，本模块因此不含这些内容。
   依赖：寄生面板 SourceRelayPanel（source-modal-relay-*.js）
   ============================================================ */
'use strict';

const RelayQoder = (() => {
  /** 顶部：PAT 输入 + PAT 登录按钮 */
  const topHtml = () => `
    <label>Qoder PAT</label>
    <input type="password" id="relay-pat" autocomplete="off" spellcheck="false"
      placeholder="复制 Qoder 网页端生成的 PAT，通常以 pt- 开头">
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn primary" id="relay-pat-login" style="width:100%;">PAT 登录获取凭据</button></div>
    </div>`;

  /** 操作区：拉模型目录（写回主弹窗模型列表） */
  const opsHtml = () => `
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-fetch-models" style="width:100%;">获取模型列表</button></div>
    </div>
    <p class="hint" id="relay-qoder-tip" style="display:none;"></p>`;

  /**
   * @param {object} c
   * @param {Function} c.call        (route, body) => Promise
   * @param {Function} c.currentCred () => 凭据框内容
   * @param {object}   c.ctx         面板上下文（onModels）
   * @param {Function} c.setCredential (json, tip) => void
   */
  function bind(c) {
    const { call, currentCred, ctx, setCredential } = c;
    const tipEl = () => document.getElementById('relay-qoder-tip');
    const showTip = t => { const el = tipEl(); if (el) { el.style.display = 'block'; el.textContent = t; } };

    document.getElementById('relay-pat-login')?.addEventListener('click', async () => {
      const inp = document.getElementById('relay-pat');
      const btn = document.getElementById('relay-pat-login');
      const pat = (inp?.value || '').trim();
      if (!pat) { App.flash('请先填写 Qoder PAT（通常以 pt- 开头）', true); return; }
      btn.disabled = true; btn.textContent = '登录中…';
      showTip('正在用 PAT 换取凭据…');
      try {
        const r = await call('qoder_pat_login', { pat });
        // 只把凭据写进凭据框（会同步主表单密钥框），不在界面回显 token
        setCredential(r.credential, '凭据已生成，保存后自动续期');
        if (inp) inp.value = '';
        showTip('凭据已生成，保存后自动续期');
      } catch (e) {
        showTip('PAT 登录失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = 'PAT 登录获取凭据';
      }
    });

    document.getElementById('relay-fetch-models')?.addEventListener('click', async () => {
      const cred = currentCred();
      if (!cred) { App.flash('请先 PAT 登录获取凭据，或在凭据框粘贴凭据 JSON', true); return; }
      const btn = document.getElementById('relay-fetch-models');
      btn.disabled = true; btn.textContent = '获取中…';
      showTip('正在从 Qoder 拉取模型目录…');
      try {
        const r = await call('qoder_probe', { credential: cred });
        const list = r.models || [];
        // 与 WorkBuddy 同路径：交给主弹窗的合并函数（保留已勾选、写入倍率）
        if (ctx.onModels) ctx.onModels(list);
        showTip('已获取 ' + list.length + ' 个模型；勾选后保存生效（倍率越低越便宜）');
      } catch (e) {
        showTip('获取失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '获取模型列表';
      }
    });
  }

  return { topHtml, opsHtml, bind };
})();
