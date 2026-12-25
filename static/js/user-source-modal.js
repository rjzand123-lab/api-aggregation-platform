/* ============================================================
   API聚合网站 · 用户端 API源编辑弹窗（user/*.html 共用）
   与 admin/source-modal.js 的差异：
   - mode='user'：不显示模型分类（自有源固定 tier=2），文案略有不同
   ============================================================ */
'use strict';

const UserSourceModal = (() => {

  async function open(src = null, opts = {}) {
    const isEdit = !!src;
    // 2026-12-23：反代渠道复用同一套渠道专属面板，接口前缀走 /api/user，
    // 归属由各接口按会话 uid 校验；普通源仍走下方原有表单。
    const presetProtocol = String(opts.protocol || '').trim();
    // 编辑反代源时无论权限是否变化都走渠道面板（否则会被普通表单的协议下拉覆盖）
    const relayProtocol = (src && src.is_relay && src.protocol) ? src.protocol : presetProtocol;
    // 正常接口协议（openai/anthropic/alipay）不走反代面板；只有反代协议才进渠道面板
    const normalProto = ['openai', 'anthropic', 'alipay'].indexOf(presetProtocol) !== -1;
    if (relayProtocol && !normalProto && typeof SourceModalRelayEntry !== 'undefined') {
      SourceModalRelayEntry.open({ src, protocol: relayProtocol, apiBase: '/api/user', onSaved: opts.onSaved });
      return;
    }
    // 空值归一化：表单模板模块内也有同名助手（各自独立，避免跨文件耦合）
    const v = s => (s === undefined || s === null) ? '' : s;
    // 列表只下发脱敏掩码；编辑弹窗需显示原始密钥，按源 id 单独取一次原文。
    let keyMap = {};
    if (isEdit && src.id) {
      try { keyMap = await App.revealSourceKeys('/api/user', src.id); }
      catch (e) { App.flash(e.message || '读取原始密钥失败', true); return; }
    }
    const rows = (src?.keys && src.keys.length)
      ? src.keys.map(k => Object.assign({}, k, {
          key_value: (k.id && keyMap[String(k.id)] !== undefined) ? keyMap[String(k.id)] : k.key_value,
        }))
      : [{ id: 0, note: '', key_value: '', enabled: true }];
    const rowHtml = rows.map((k, i) => `
      <div class="skey-row" data-idx="${i}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="该服务商给你的 API Key" value="${App.esc(v(k.key_value))}">
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`).join('');
    let models = [];
    const srcMeta = (src && typeof src.model_meta === 'object') ? (src.model_meta || {}) : {};
    // 模块 F：源级模型别名 {源内模型名: 对外别名}，编辑时回填到各模型行
    const aliasMap = App.jsonObj(src?.model_aliases);
    try {
      (JSON.parse(src?.models || '[]') || []).forEach(id => {
        const m = srcMeta[id] || {};
        models.push({
          id: String(id),
          alias: aliasMap[id] || aliasMap[String(id).toLowerCase()] || '',
          on: true,
          vis: App.arr(src?.vision_models).indexOf(id) !== -1,
          // 该模型支持的思考档位（原生写法）；未声明为 []
          effortOptions: App.effortOpts(m.effort_json),
          // 模型能力（窗口/输出上限/工具/上下文模式）：编辑时回填，保存时随 model_meta 提交
          cap: (typeof ModelCapabilityUI !== 'undefined') ? ModelCapabilityUI.fromMeta(m) : {},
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
    const close = App.modal(UserSourceModalForm.html(src, isEdit, rowHtml, presetProtocol), false);
    // 新版布局：左侧分节目录 + 右侧当前节（仅视觉壳，不改字段与绑定）
    if (typeof SourceModalShell !== 'undefined') SourceModalShell.enhance(close.root);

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

    // 模型列表渲染已拆到 user-source-modal-models.js
    const renderModels = keyword => UserSourceModalModels.render(models, keyword);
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
        const r = await Api.call('/api/user?route=source_fetch_models', { method: 'POST', body: { id: src ? src.id : 0 }, csrf: true });
        // 后端 source_fetch_models 返回的是**字符串数组**（纯上游 ID），不是对象数组。
        // 早期按对象读：m.id 全是 undefined，所有模型折叠成一条空壳行，列表看起来是空白。
        // 这里同时兼容字符串与对象两种形状，无 id 的脏数据直接跳过。
        (r.models || []).forEach(raw => {
          const m = typeof raw === 'string' ? { id: raw } : (raw || {});
          const id = m.id;
          if (id === undefined || id === null || id === '') return;
          if (!models.some(x => x.id === id)) {
            models.push({ id, on: false, vis: !!m.vision, meta: { free: false, vision: !!m.vision, coding: false, chat: true, speed_ms: 0 } });
          }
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
      if (!isEdit) { App.flash('新源需先保存一次，再打开弹窗测速', true); return; }
      const btn = document.getElementById('models-speed');
      const tip = document.getElementById('models-tip');
      btn.disabled = true; btn.textContent = '测速中…';
      tip.style.display = 'block'; tip.textContent = '正在逐个测速，约每模型数秒…';
      try {
        const r = await Api.call('/api/user?route=source_speed_test', { method: 'POST', body: { id: src.id }, csrf: true });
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
      // 防连点：提交期间禁用保存按钮，避免同一表单被重复 POST 刷出多次保存与报错
      const submitBtn = e.submitter || e.target.querySelector('button[type="submit"]');
      if (submitBtn && submitBtn.disabled) return;
      if (submitBtn) submitBtn.disabled = true;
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
      if (!keys.length) { if (submitBtn) submitBtn.disabled = false; App.flash('至少填写一个上游密钥', true); return; }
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
        // 模块 F：别名表（只提交启用且有别名的模型；后端负责校验并给出具体错误）
        model_aliases: Object.fromEntries(
          models.filter(m => m.on && m.alias && m.alias !== m.id).map(m => [m.id, m.alias])),
        extra_headers: f.extra_headers.value,
        // 限流状态码：留空由后端回落默认 429；填写则后端校验并归一化
        rate_limit_codes: (f.rate_limit_codes?.value || '').trim(),
        status: f.status.checked ? 1 : 0,
        // 模型标签：model_meta（免费/多模态/编程/聊天 + 测速）
        model_meta: Object.fromEntries(models.map(m => [m.id, {
          is_free: m.meta.free ? 1 : 0,
          vision: (m.vis || m.meta.vision) ? 1 : 0,
          coding: m.meta.coding ? 1 : 0,
          chat: m.meta.chat ? 1 : 0,
          speed_ms: m.meta.speed_ms || 0,
          coding_ref: m.meta.coding_ref || '',
          coding_ref_note: m.meta.coding_ref_note || '',
          // 模型能力（docs/MODEL_QUALITY_GUARD_DESIGN.md 8.4）：null=未知，后端存 NULL
          ...(typeof ModelCapabilityUI !== 'undefined' ? ModelCapabilityUI.toPayload(m.cap) : {}),
        }])),
      };
      try {
        const r = await Api.call('/api/user?route=source_save', { method: 'POST', body, csrf: true });
        close();
        if (r && Array.isArray(r.warnings) && r.warnings.length) {
          App.flash('已保存。注意：' + r.warnings.join('；'));
        } else {
          App.flash('已保存');
        }
      } catch (err) { App.flash(err.message, true); }
      finally { if (submitBtn) submitBtn.disabled = false; }
    });
  }

  return { open };
})();
