/* ============================================================
   API聚合网站 · 用户端 API源编辑弹窗（user/*.html 共用）
   与 admin/source-modal.js 的差异：
   - mode='user'：不显示模型分类（自有源固定 tier=2），文案略有不同
   ============================================================ */
'use strict';

const UserSourceModal = (() => {

  const guessVision = id => /(^|[^a-z])(vision|vlm|multimodal|image|img2img|llava|clip|idefics|phi-3-vision|qwen-vl|glm-4v|gemini|gpt-4o|reka)([^a-z]|$)/i.test(id);

  function open(src = null) {
    const isEdit = !!src;
    const v = s => (s === undefined || s === null) ? '' : s;
    const rows = (src?.keys && src.keys.length) ? src.keys : [{ id: 0, note: '', key_value: '', enabled: true }];
    const rowHtml = rows.map((k, i) => `
      <div class="skey-row" data-idx="${i}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="该服务商给你的 API Key" value="${App.esc(v(k.key_value))}">
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`).join('');
    let models = [];
    try {
      (JSON.parse(src?.models || '[]') || []).forEach(id => {
        models.push({ id: String(id), on: true, vis: App.arr(src?.vision_models).indexOf(id) !== -1 });
      });
    } catch (e) {}
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑 API 源' : '接入自己的API'}</h3>
        <div class="modal-sub">上游协议在下方选择（OpenAI 兼容 / Anthropic Messages），网关按所选协议收发；自有源对本人不限密钥档位，路由时优先于后台全局源。一个源可配多个密钥，顺序主备自动切换。</div>
        <form id="src-form">
          <div class="row">
            <div><label>名称</label><input type="text" name="name" value="${App.esc(v(src?.name))}" required></div>
            <div><label>优先级（越小越先用）</label><input type="number" name="priority" value="${v(src?.priority) || 100}"></div>
          </div>
          <label>上游完整URL（含路径）</label>
          <input type="text" name="base_url" value="${App.esc(v(src?.base_url))}" placeholder="https://api.deepseek.com/v1/chat/completions" required>
          <label>上游协议</label>
          <select name="protocol">
            <option value="openai" ${!src || (src.protocol || 'openai') === 'openai' ? 'selected' : ''}>OpenAI 兼容（/chat/completions）</option>
            <option value="anthropic" ${src?.protocol === 'anthropic' ? 'selected' : ''}>Anthropic Messages（/v1/messages）</option>
          </select>
          <label>上游密钥（多密钥顺序主备）</label>
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost" id="skey-add">＋ 添加密钥</button>
          <label>余额查询URL（可选）</label>
          <input type="text" name="balance_url" value="${App.esc(v(src?.balance_url))}" placeholder="https://api.deepseek.com/user/balance">
          <label>支持模型（从 API 获取或手动输入；勾选=启用该模型，勾选"图片"=多模态）</label>
          <div class="skey-row">
            <input type="text" id="models-input" placeholder="模型名，逗号分隔，回车或点添加">
            <button type="button" class="btn ghost" id="models-add">添加</button>
            <button type="button" class="btn ghost" id="models-fetch">从 API 获取</button>
          </div>
          ${isEdit ? '' : '<p class="hint">为安全起见，需先保存该源，再重新打开编辑弹窗，才能从 API 获取模型列表</p>'}
          <div id="models-tip" class="hint" style="display:none;"></div>
          <div class="models-box" id="models-box"></div>
          <label>模型映射（JSON对象，可选）</label>
          <textarea name="model_map" placeholder='{"deepseek":"deepseek-v4-pro"}'>${App.esc(v(src?.model_map))}</textarea>
          <label>附加请求头（JSON对象，可选）</label>
          <textarea name="extra_headers" placeholder='{"X-Api-Key":"sk-xxx"}'>${App.esc(v(src?.extra_headers))}</textarea>
          <label style="margin-top:12px;"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该源</label>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`, false);

    document.getElementById('skey-add').addEventListener('click', () => {
      const list = document.getElementById('skey-list');
      const div = document.createElement('div');
      div.className = 'skey-row';
      div.innerHTML = '<input type="text" class="skey-note" placeholder="备注（主账号/备用）"><input type="text" class="skey-val" placeholder="该服务商给你的 API Key"><label class="skey-en"><input type="checkbox" class="skey-on" checked>启用</label><button type="button" class="btn sm danger skey-del">删除</button>';
      list.appendChild(div);
      const bindSkeyRow = el => el.querySelector('.skey-del')?.addEventListener('click', () => el.remove());
      bindSkeyRow(div);
    });
    document.querySelectorAll('.skey-row').forEach(el => el.querySelector('.skey-del')?.addEventListener('click', () => el.remove()));

    const renderModels = () => {
      const box = document.getElementById('models-box');
      if (!models.length) { box.innerHTML = '<p class="empty" style="padding:12px;">暂无模型，从 API 获取或手动输入添加</p>'; return; }
      box.innerHTML = models.map((m, i) => `
        <div class="model-item">
          <label class="mi-on"><input type="checkbox" data-i="${i}" class="mi-on-cb" ${m.on ? 'checked' : ''}>启用</label>
          <span class="mi-name" title="${App.esc(m.id)}">${App.esc(m.id)}</span>
          <label class="mi-vis"><input type="checkbox" data-i="${i}" class="mi-vis-cb" ${m.vis ? 'checked' : ''}>图片</label>
        </div>`).join('');
      box.querySelectorAll('.mi-on-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].on = cb.checked; }));
      box.querySelectorAll('.mi-vis-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].vis = cb.checked; }));
    };
    const addModels = raw => {
      raw.split(',').map(s => s.trim()).filter(Boolean).forEach(id => {
        if (!models.some(m => m.id === id)) models.push({ id, on: true, vis: guessVision(id) });
      });
      document.getElementById('models-input').value = '';
      renderModels();
    };
    document.getElementById('models-add').addEventListener('click', () => addModels(document.getElementById('models-input').value));
    document.getElementById('models-input').addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); addModels(e.target.value); } });
    document.getElementById('models-fetch').addEventListener('click', async () => {
      const btn = document.getElementById('models-fetch');
      btn.disabled = true; btn.textContent = '获取中…';
      const tip = document.getElementById('models-tip');
      try {
        const r = await Api.call('/api/user.php?route=source_fetch_models', { method: 'POST', body: { id: src ? src.id : 0 }, csrf: true });
        (r.models || []).forEach(m => {
          if (!models.some(x => x.id === m.id)) models.push({ id: m.id, on: false, vis: !!m.vision });
        });
        tip.style.display = 'block';
        tip.textContent = '已从 ' + r.url + ' 获取 ' + (r.models || []).length + ' 个模型，默认不启用（需手动勾选），图片勾选已按模型名自动预判（可手动调整）';
        renderModels();
      } catch (err) {
        tip.style.display = 'block';
        tip.textContent = '获取失败：' + err.message;
      } finally {
        btn.disabled = false; btn.textContent = '从 API 获取';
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
        status: f.status.checked ? 1 : 0,
      };
      try {
        await Api.call('/api/user.php?route=source_save', { method: 'POST', body, csrf: true });
        close();
        App.flash('已保存');
      } catch (err) { App.flash(err.message, true); }
    });
  }

  return { open };
})();