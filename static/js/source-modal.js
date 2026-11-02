/* ============================================================
   API聚合网站 · API源编辑弹窗（管理后台 / 个人中心共用）
   mode: 'admin' → /api/admin.php，显示模型分类（tier）
         'user'  → /api/user.php，不显示分类（自有源固定 tier=2）
   调用：SourceModal.open({ src, mode, onSaved })
   ============================================================ */
'use strict';

const SourceModal = (() => {

  function open(opts) {
    const { src = null, mode = 'admin', onSaved } = opts;
    const isEdit = !!src;
    const isAdmin = mode === 'admin';
    const apiBase = isAdmin ? '/api/admin.php' : '/api/user.php';
    const v = s => (s === undefined || s === null) ? '' : s;
    const rows = (src?.keys && src.keys.length) ? src.keys : [{ id: 0, note: '', key_value: '', enabled: true }];
    // WorkBuddy 渠道要整份凭据 JSON（含 refreshToken 才能自动续期），不是单个 Key
    const keyPlaceholder = isAdmin
      ? (src?.protocol === 'workbuddy'
          ? 'WorkBuddy 凭据 JSON：{"accessToken":"...","refreshToken":"...","uid":"...","domain":"www.workbuddy.ai","enterpriseId":""}'
          : '该服务商的 API Key')
      : '该服务商给你的 API Key';
    const rowHtml = rows.map((k, i) => `
      <div class="skey-row" data-idx="${i}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="${keyPlaceholder}" value="${App.esc(v(k.key_value))}">
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`).join('');
    // 模型列表状态：{ id, on(启用), vis(多模态), meta:{free,coding,chat,speed_ms} }
    let models = [];
    const srcMeta = (src && typeof src.model_meta === 'object') ? (src.model_meta || {}) : {};
    try {
      (JSON.parse(src?.models || '[]') || []).forEach(id => {
        const m = srcMeta[id] || {};
        models.push({
          id: String(id),
          on: true,
          vis: App.arr(src?.vision_models).indexOf(id) !== -1,
          meta: {
            free: +m.is_free === 1,
            vision: +m.vision === 1,
            coding: +m.coding === 1,
            chat: +m.chat === 1 || +m.chat === 0 ? +m.chat === 1 : true,
            speed_ms: +m.speed_ms || 0,
            coding_ref: m.coding_ref || '',
            coding_ref_note: m.coding_ref_note || '',
          },
        });
      });
    } catch (e) {}
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑 API 源' : (isAdmin ? '新增 API 源' : '接入自己的API')}</h3>
        <div class="modal-sub">${isAdmin
          ? '一个源可配多个上游密钥，请求按顺序使用：第一个启用密钥优先，失败自动切换下一个。'
          : '上游为 OpenAI 兼容接口；自有源对本人不限密钥档位，路由时优先于后台全局源。一个源可配多个密钥，顺序主备自动切换。'}</div>
        <form id="src-form">
          <div class="row">
            <div><label>名称</label><input type="text" name="name" value="${App.esc(v(src?.name))}" required></div>
            <div><label>优先级（越小越先用）</label><input type="number" name="priority" value="${v(src?.priority) || 100}"></div>
          </div>
          ${isAdmin ? `
          <label>模型分类</label>
          <select name="tier">
            <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>免费（免费密钥可调）</option>
            <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中等（中等密钥可调）</option>
            <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级（高级密钥可调）</option>
            <option value="3" ${src && +src.tier === 3 ? 'selected' : ''}>付费（仅付费密钥/全权限可调）</option>
          </select>` : ''}
          <label>上游完整URL（含路径）</label>
          <input type="text" name="base_url" value="${App.esc(v(src?.base_url))}" placeholder="https://api.deepseek.com/v1/chat/completions" required>
          <label>上游协议</label>
          <select name="protocol">
            <option value="openai" ${!src || (src.protocol || 'openai') === 'openai' ? 'selected' : ''}>OpenAI 兼容（/chat/completions）</option>
            <option value="anthropic" ${src?.protocol === 'anthropic' ? 'selected' : ''}>Anthropic Messages（/v1/messages）</option>
            ${isAdmin ? `<option value="workbuddy" ${src?.protocol === 'workbuddy' ? 'selected' : ''}>WorkBuddy（CodeBuddy 私有身份头 + 自动续期）</option>` : ''}
          </select>
          <label>上游密钥（多密钥顺序主备）</label>
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost" id="skey-add">＋ 添加密钥</button>
          <label>余额查询URL（${isAdmin ? '可选，DeepSeek 为 /user/balance' : '可选'}）</label>
          <input type="text" name="balance_url" value="${App.esc(v(src?.balance_url))}" placeholder="https://api.deepseek.com/user/balance">
          <label>支持模型（从 API 获取或手动输入；勾选=启用该模型，勾选"图片"=多模态）</label>
          <div class="skey-row">
            <input type="text" id="models-input" placeholder="输入关键词过滤模型列表；或输入模型名，逗号分隔，回车/点添加">
            <button type="button" class="btn ghost" id="models-add">添加</button>
            <button type="button" class="btn ghost" id="models-fetch">从 API 获取</button>
            <button type="button" class="btn ghost" id="models-speed">一键测速</button>
          </div>
          ${isEdit ? '' : '<p class="hint">为安全起见，需先保存该源，再重新打开编辑弹窗，才能从 API 获取模型列表</p>'}
          <div id="models-tip" class="hint" style="display:none;"></div>
          <div class="models-box" id="models-box"></div>
          <label>模型映射（JSON对象，可选）</label>
          <textarea name="model_map" placeholder='${isAdmin ? '{"glm-4":"glm-4.7-flash"}' : '{"deepseek":"deepseek-v4-pro"}'}'>${App.esc(v(src?.model_map))}</textarea>
          <label>附加请求头（JSON对象，可选）</label>
          <textarea name="extra_headers" placeholder='{"X-Api-Key":"sk-xxx"}'>${App.esc(v(src?.extra_headers))}</textarea>
          <label style="margin-top:12px;"><input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''}> 走代理（该源国内无法直连时，经全局代理转发）</label>
          <label style="margin-top:12px;"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该源</label>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`, false);

    // 多密钥行：添加 / 删除
    document.getElementById('skey-add').addEventListener('click', () => {
      const list = document.getElementById('skey-list');
      const div = document.createElement('div');
      div.className = 'skey-row';
      div.innerHTML = '<input type="text" class="skey-note" placeholder="备注（主账号/备用）"><input type="text" class="skey-val" placeholder="该服务商给你的 API Key"><label class="skey-en"><input type="checkbox" class="skey-on" checked>启用</label><button type="button" class="btn sm danger skey-del">删除</button>';
      list.appendChild(div);
      bindSkeyRow(div);
    });
    const bindSkeyRow = el => el.querySelector('.skey-del')?.addEventListener('click', () => el.remove());
    document.querySelectorAll('.skey-row').forEach(bindSkeyRow);

    // 模型列表：固定区域渲染，每行 = 启用勾选 + 模型名 + 图片勾选
    // keyword 非空时按模型名包含过滤（大小写不敏感）；data-i 始终保留原始数组索引，
    // 这样勾选/图片事件仍正确写回 models 原数组，与过滤无关
    const renderModels = (keyword = '') => {
      const box = document.getElementById('models-box');
      if (!models.length) { box.innerHTML = '<p class="empty" style="padding:12px;">暂无模型，从 API 获取或手动输入添加</p>'; return; }
      const kw = keyword.trim().toLowerCase();
      const list = models.map((m, i) => ({ m, i }))
        .filter(({ m }) => !kw || m.id.toLowerCase().includes(kw));
      if (!list.length) {
        box.innerHTML = `<p class="empty" style="padding:12px;">没有匹配「${App.esc(keyword.trim())}」的模型</p>`;
        return;
      }
      box.innerHTML = list.map(({ m, i }) => `
        <div class="model-item">
          <label class="mi-on"><input type="checkbox" data-i="${i}" class="mi-on-cb" ${m.on ? 'checked' : ''}>启用</label>
          <span class="mi-name" title="${App.esc(m.id)}">${App.esc(m.id)}</span>
          <span class="mi-meta">
            <label title="免费（不按量计费）"><input type="checkbox" data-i="${i}" class="mi-free-cb" ${m.meta.free ? 'checked' : ''}>免费</label>
            <label title="多模态（支持图片输入）"><input type="checkbox" data-i="${i}" class="mi-vis-cb" ${(m.vis || m.meta.vision) ? 'checked' : ''}>图片</label>
            <label title="编程能力强"><input type="checkbox" data-i="${i}" class="mi-coding-cb" ${m.meta.coding ? 'checked' : ''}>编程</label>
            <label title="适合日常聊天"><input type="checkbox" data-i="${i}" class="mi-chat-cb" ${m.meta.chat ? 'checked' : ''}>聊天</label>
            <input type="text" class="mi-ref-input" data-i="${i}" maxlength="3" placeholder="参考分" value="${m.meta.coding_ref ? +m.meta.coding_ref : ''}" title="编程参考分 0-100（公开数据自动打分，≥65 自动勾编程）：${m.meta.coding_ref ? '当前 ' + m.meta.coding_ref + ' 分 — ' + App.esc(m.meta.coding_ref_note) : '留空不标注（可手动填数值）'}">
            <span class="mi-speed" title="最近测速结果">${m.meta.speed_ms ? m.meta.speed_ms + 'ms' : '—'}</span>
          </span>
        </div>`).join('');
      box.querySelectorAll('.mi-on-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].on = cb.checked; }));
      box.querySelectorAll('.mi-vis-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].vis = cb.checked; models[+cb.dataset.i].meta.vision = cb.checked; }));
      box.querySelectorAll('.mi-free-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].meta.free = cb.checked; }));
      box.querySelectorAll('.mi-coding-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].meta.coding = cb.checked; }));
      box.querySelectorAll('.mi-chat-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].meta.chat = cb.checked; }));
      box.querySelectorAll('.mi-ref-input').forEach(inp => inp.addEventListener('input', () => { const m = models[+inp.dataset.i]; const v = parseInt(inp.value, 10); m.meta.coding_ref = (!isNaN(v) && v > 0 && v <= 100) ? v : 0; }));
    };
    const addModels = raw => {
      raw.split(',').map(s => s.trim()).filter(Boolean).forEach(id => {
        // 图片能力不按名字猜：手动添加时默认不勾，由用户在列表里确认（上游能力才可信）
        if (!models.some(m => m.id === id)) models.push({ id, on: true, vis: false, meta: { free: false, vision: false, coding: false, chat: true, speed_ms: 0 } });
      });
      document.getElementById('models-input').value = '';
      renderModels();
    };
    document.getElementById('models-add').addEventListener('click', () => addModels(document.getElementById('models-input').value));
    document.getElementById('models-input').addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); addModels(e.target.value); } });
    // 实时过滤：输入关键词按模型名模糊过滤下方列表（空输入显示全部）
    document.getElementById('models-input').addEventListener('input', e => renderModels(e.target.value));
    document.getElementById('models-fetch').addEventListener('click', async () => {
      const btn = document.getElementById('models-fetch');
      btn.disabled = true; btn.textContent = '获取中…';
      const tip = document.getElementById('models-tip');
      try {
        const r = await Api.call(apiBase + '?route=source_fetch_models', { method: 'POST', body: { id: src ? src.id : 0 }, csrf: true });
        (r.models || []).forEach(m => {
          if (!models.some(x => x.id === m.id)) models.push({ id: m.id, on: false, vis: !!m.vision, meta: { free: false, vision: !!m.vision, coding: false, chat: true, speed_ms: 0 } });
        });
        tip.style.display = 'block';
        tip.textContent = '已从 ' + r.url + ' 获取 ' + (r.models || []).length + ' 个模型，默认不启用（需手动勾选）；勾选"免费/图片/编程/聊天"可标注模型属性，点"一键测速"测量延迟。输入框可过滤模型列表';
        renderModels();
      } catch (err) {
        tip.style.display = 'block';
        tip.textContent = '获取失败：' + err.message;
      } finally {
        btn.disabled = false; btn.textContent = '从 API 获取';
      }
    });
    // 一键测速：对已配置的全部模型逐个发最小请求，写库并在行内显示延迟
    document.getElementById('models-speed').addEventListener('click', async () => {
      if (!models.length) { App.flash('先配置或获取模型再测速', true); return; }
      if (!src && !isAdmin) { App.flash('新源需先保存一次，再打开弹窗测速', true); return; }
      const btn = document.getElementById('models-speed');
      const tip = document.getElementById('models-tip');
      btn.disabled = true; btn.textContent = '测速中…';
      tip.style.display = 'block'; tip.textContent = '正在逐个测速，约每模型数秒…';
      try {
        const r = await Api.call(apiBase + '?route=source_speed_test', { method: 'POST', body: { id: src ? src.id : 0 }, csrf: true });
        (r.results || []).forEach(res => {
          const hit = models.find(m => m.id === res.model);
          if (hit) hit.meta.speed_ms = res.ok ? res.ms : 0;
        });
        const okN = (r.results || []).filter(x => x.ok).length;
        tip.textContent = '测速完成：' + okN + '/' + (r.results || []).length + ' 个模型成功，延迟已更新（保存后生效）';
        renderModels();
      } catch (err) {
        tip.style.display = 'block';
        tip.textContent = '测速失败：' + err.message;
      } finally {
        btn.disabled = false; btn.textContent = '一键测速';
      }
    });
    renderModels();

    document.getElementById('src-form').addEventListener('submit', async e => {
      e.preventDefault();
      const f = e.target;
      const keys = [];
      document.querySelectorAll('#skey-list .skey-row').forEach(el => {
        const kv = el.querySelector('.skey-val').value.trim();
        if (!kv) return;
        keys.push({
          id: 0,
          note: el.querySelector('.skey-note').value.trim(),
          key_value: kv,
          enabled: el.querySelector('.skey-on').checked ? 1 : 0,
        });
      });
      if (!keys.length) { App.flash('至少填写一个上游密钥', true); return; }
      const body = {
        id: src ? src.id : 0,
        name: f.name.value.trim(),
        priority: +f.priority.value,
        base_url: f.base_url.value.trim(),
        protocol: f.protocol.value,
        keys,
        balance_url: f.balance_url.value.trim(),
        models: models.filter(m => m.on).map(m => m.id),
        vision_models: models.filter(m => m.on && m.vis).map(m => m.id),
        model_map: f.model_map.value,
        extra_headers: f.extra_headers.value,
        use_proxy: f.use_proxy.checked ? 1 : 0,
        status: f.status.checked ? 1 : 0,
        // 模型标签：model_meta（免费/多模态/编程/聊天 + 测速）。数据随 models 全量提交，后端覆盖写
        model_meta: Object.fromEntries(models.map(m => [m.id, {
          is_free: m.meta.free ? 1 : 0,
          vision: (m.vis || m.meta.vision) ? 1 : 0,
          coding: m.meta.coding ? 1 : 0,
          chat: m.meta.chat ? 1 : 0,
          speed_ms: m.meta.speed_ms || 0,
          coding_ref: m.meta.coding_ref || '',
          coding_ref_note: m.meta.coding_ref_note || '',
        }])),
      };
      if (isAdmin) body.tier = +f.tier.value;
      try {
        await Api.call(apiBase + '?route=source_save', { method: 'POST', body, csrf: true });
        close();
        App.flash('已保存');
        if (onSaved) onSaved();
      } catch (err) { App.flash(err.message, true); }
    });
  }

  return { open };
})();
