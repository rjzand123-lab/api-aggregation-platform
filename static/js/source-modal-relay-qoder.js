/* Qoder 渠道面板：PAT 引导换凭据 + 拉模型/额度/签到 + 付费能力按钮（不显 token）。 */
'use strict';

const RelayQoder = (() => {
  /** Qoder 官方 PAT 生成页（按区域二选一，均为硬编码常量，不接用户输入）。 */
  const PAT_URLS = {
    china: 'https://qoder.com.cn/account/integrations',
    global: 'https://qoder.com/account/integrations',
  };
  const patUrl = () => PAT_URLS[(document.getElementById('relay-qoder-region')?.value || 'china')] || PAT_URLS.china;

  /** 顶部：两步引导——① 跳转生成页 ② 粘贴 PAT 换凭据 */
  const topHtml = () => `
    <p class="hint">第 1 步：到 Qoder 网页端生成 PAT（通常以 <b>pt-</b> 开头），复制回下面输入框。</p>
    <div class="row" style="margin-top:6px;">
      <div>
        <label>账号区域</label>
        <select id="relay-qoder-region">
          <option value="china" selected>国内版（qoder.com.cn）</option>
          <option value="global">国际版（qoder.com / qoder.sh）</option>
        </select>
      </div>
    </div>
    <div class="row" style="margin-top:6px;">
      <div><a class="btn ghost" id="relay-qoder-pat-link" href="${PAT_URLS.china}" target="_blank" rel="noopener noreferrer"
        style="width:100%;display:block;text-align:center;text-decoration:none;">① 打开 Qoder PAT 生成页 ↗</a></div>
    </div>
    <p class="hint mono" id="relay-qoder-pat-url" style="word-break:break-all;">${PAT_URLS.china}</p>
    <label>Qoder PAT</label>
    <input type="password" id="relay-pat" autocomplete="off" spellcheck="false"
      placeholder="粘贴网页端生成的 pt- 开头 PAT">
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn primary" id="relay-pat-login" style="width:100%;">② 用 PAT 换取凭据</button></div>
    </div>
    <div class="row" style="margin-top:6px;">
      <div><button type="button" class="btn ghost" id="relay-qoder-oauth" style="width:100%;">③ 通过 Qoder 登录（浏览器授权）</button></div>
    </div>
    <p class="hint" id="relay-qoder-oauth-tip" style="display:none;"></p>`;

  /** 操作区：拉模型目录 + 额度 / 每日签到（对齐 dsh 插件 qoder 面板的能力） */
  const opsHtml = () => `
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-fetch-models" style="width:100%;">获取模型列表</button></div>
    </div>
    <div class="row" style="margin-top:6px;">
      <div><button type="button" class="btn ghost" id="relay-qoder-credits" style="width:100%;">查询额度</button></div>
      <div><button type="button" class="btn ghost" id="relay-qoder-checkin" style="width:100%;">领取今日奖励</button></div>
    </div>
    <p class="hint" id="relay-qoder-tip" style="display:none;"></p>` + mediaHtml() + advancedHtml();

  /** 高级设置（仅管理端全局项；用户端不渲染） */
  const advancedHtml = () => (typeof window !== 'undefined' && window.__relayUserSide) ? '' : `
    <div class="row" style="margin-top:10px;">
      <div>
        <label>历史思考回放</label>
        <select id="relay-qoder-thinking">
          <option value="1" selected>保留（默认，模型可见以前的思考）</option>
          <option value="0">剥离（省 token）</option>
        </select>
      </div>
      <div>
        <label>排队等待上限（秒）</label>
        <input type="number" id="relay-qoder-queue" min="30" max="3600" step="10" value="600">
      </div>
    </div>
    <p class="hint" id="relay-qoder-adv-tip" style="margin:6px 0 0;display:none;"></p>`;

  /** 付费能力按钮（显式点击才扣额度） */
  const mediaHtml = () => `
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-qoder-websearch" style="width:100%;">联网搜索</button></div>
      <div><button type="button" class="btn ghost" id="relay-qoder-imgsearch" style="width:100%;">图片搜索</button></div>
    </div>
    <div class="row" style="margin-top:6px;">
      <div><button type="button" class="btn ghost" id="relay-qoder-draw" style="width:100%;">文生图</button></div>
      <div><button type="button" class="btn ghost" id="relay-qoder-video" style="width:100%;">文生视频</button></div>
    </div>`;

  /** @param c {call, currentCred, ctx, setCredential} */
  function bind(c) {
    const { call, currentCred, ctx, setCredential } = c;
    const tipEl = () => document.getElementById('relay-qoder-tip');
    const showTip = t => { const el = tipEl(); if (el) { el.style.display = 'block'; el.textContent = t; } };

    // 区域切换：同步 PAT 生成页链接与展示文本
    document.getElementById('relay-qoder-region')?.addEventListener('change', () => {
      const link = document.getElementById('relay-qoder-pat-link');
      const text = document.getElementById('relay-qoder-pat-url');
      if (link) link.setAttribute('href', patUrl());
      if (text) text.textContent = patUrl();
    });

    document.getElementById('relay-pat-login')?.addEventListener('click', async () => {
      const inp = document.getElementById('relay-pat');
      const btn = document.getElementById('relay-pat-login');
      const pat = (inp?.value || '').trim();
      if (!pat) { App.flash('请先填写 Qoder PAT（通常以 pt- 开头）', true); return; }
      btn.disabled = true; btn.textContent = '换取中…';
      showTip('正在用 PAT 换取凭据…');
      try {
        const region = document.getElementById('relay-qoder-region')?.value || 'china';
        const r = await call('qoder_pat_login', { pat, region });
        // 只把凭据写进凭据框（会同步主表单密钥框），不在界面回显 token
        setCredential(r.credential, '凭据已生成，保存后自动续期');
        if (inp) inp.value = '';
        showTip('凭据已生成，保存后自动续期');
      } catch (e) {
        showTip('PAT 登录失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '② 用 PAT 换取凭据';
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

    // 网页授权：打开 qoder 官网选账号，轮询 deviceToken/poll 拿凭据
    // 高级设置（仅管理端）：历史思考回放 + 排队等待上限
    const advSel = document.getElementById('relay-qoder-thinking');
    const advQueue = document.getElementById('relay-qoder-queue');
    if (advSel && typeof Api !== 'undefined' && !(typeof window !== 'undefined' && window.__relayUserSide)) {
      Api.call('/api/admin?route=relay_qoder_settings', { method: 'POST', body: {}, csrf: true })
        .then(r => { advSel.value = r.preserve_thinking ? '1' : '0'; if (advQueue) advQueue.value = r.queue_max_wait || 600; })
        .catch(() => {});
      const save = async () => {
        try {
          await Api.call('/api/admin?route=relay_qoder_settings', { method: 'POST', body: { preserve_thinking: advSel.value === '1', queue_max_wait: Number(advQueue?.value || 600) }, csrf: true });
          App.flash('已保存 Qoder 高级设置');
        } catch (e) { App.flash('保存失败：' + e.message, true); }
      };
      advSel.addEventListener('change', save);
      advQueue?.addEventListener('change', save);
    }
    document.getElementById('relay-qoder-oauth')?.addEventListener('click', async () => {
      const btn = document.getElementById('relay-qoder-oauth');
      const tip = document.getElementById('relay-qoder-oauth-tip');
      const region = document.getElementById('relay-qoder-region')?.value || 'china';
      btn.disabled = true; btn.textContent = '发起授权…';
      try {
        const begin = await call('qoder_oauth_begin', { region });
        if (begin.url) window.open(begin.url, '_blank', 'noopener');
        if (tip) { tip.style.display = 'block'; tip.textContent = '已打开 Qoder 授权页，请在浏览器中完成登录授权…'; }
        const deadline = Date.now() + 9 * 60 * 1000;
        let done = false;
        while (Date.now() < deadline) {
          await new Promise(r => setTimeout(r, 2000));
          try {
            const p = await call('qoder_oauth_poll', { state: begin.state });
            if (p.pending) continue;
            if (p.credential) {
              setCredential(p.credential, '网页授权成功，保存后自动续期');
              if (tip) { tip.textContent = '授权成功，已填入凭据'; }
              App.flash('Qoder 网页授权成功');
              done = true;
              break;
            }
          } catch (e) {
            if (tip) tip.textContent = '轮询失败：' + e.message;
            break;
          }
        }
        if (!done && tip) tip.textContent = '尚未完成授权（可再点一次重新发起）';
      } catch (e) {
        if (tip) { tip.style.display = 'block'; tip.textContent = '发起授权失败：' + e.message; }
      } finally {
        btn.disabled = false; btn.textContent = '③ 通过 Qoder 登录（浏览器授权）';
      }
    });

    // 额度：主额度 + 加油包合并账（服务端 QoderFetchCredits 的两条来源依次尝试）
    document.getElementById('relay-qoder-credits')?.addEventListener('click', async () => {
      const cred = currentCred();
      if (!cred) { App.flash('请先 PAT 登录获取凭据，或在凭据框粘贴凭据 JSON', true); return; }
      const btn = document.getElementById('relay-qoder-credits');
      btn.disabled = true; btn.textContent = '查询中…';
      showTip('正在向 Qoder 查询额度…');
      try {
        const r = await call('qoder_credits', { credential: cred });
        const bits = [];
        if (r.remain !== null && r.remain !== undefined) bits.push('剩余 ' + r.remain);
        if (r.total !== null && r.total !== undefined) bits.push('总额 ' + r.total);
        if (r.consumed !== null && r.consumed !== undefined) bits.push('已用 ' + r.consumed);
        showTip(r.message || (bits.length ? bits.join(' · ') : '额度已查询'));
      } catch (e) {
        showTip('额度查询失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '查询额度';
      }
    });

    // 付费能力：显式点击才发请求（弹窗内二次确认）
    const media = () => (typeof RelayQoderMedia !== 'undefined' ? RelayQoderMedia.create({ call, currentCred }) : null);
    const onMedia = (id, kind) => { document.getElementById(id)?.addEventListener('click', () => { const m = media(); if (m) m.open(kind); }); };
    onMedia('relay-qoder-websearch', 'search');
    onMedia('relay-qoder-imgsearch', 'image_search');
    onMedia('relay-qoder-draw', 'draw');
    onMedia('relay-qoder-video', 'video');

    // 签到：真发 POST claim；claimed/already/unsupported 都算正常结论，只有网络/上游错误才报错
    document.getElementById('relay-qoder-checkin')?.addEventListener('click', async () => {
      const cred = currentCred();
      if (!cred) { App.flash('请先 PAT 登录获取凭据，或在凭据框粘贴凭据 JSON', true); return; }
      const btn = document.getElementById('relay-qoder-checkin');
      btn.disabled = true; btn.textContent = '领取中…';
      showTip('正在领取今日奖励…');
      try {
        const r = await call('qoder_checkin', { credential: cred });
        showTip(r.message || '已处理');
        App.flash(r.message || '已处理', r.state === 'unsupported');
      } catch (e) {
        showTip('领取失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '领取今日奖励';
      }
    });
  }

  return { topHtml, opsHtml, bind };
})();
