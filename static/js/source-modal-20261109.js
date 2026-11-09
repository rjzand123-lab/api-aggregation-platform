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
    // hideRelay：从「API 源」页打开时隐藏反代 Tab（反代渠道已迁到独立页面管理）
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
          // 编辑既有源：后端 model_meta_for_source 会带 multiplier，必须读回 m.mult
          mult: (m.multiplier === undefined || m.multiplier === null) ? null : m.multiplier,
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
    const close = App.modal(SourceModalView.build({ src, isEdit, isAdmin, hideRelay: opts.hideRelay, rowHtml }), false);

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

    // 模型列表逻辑抽到 source-modal-models.js；须在 Tab 之前初始化（反代面板回调要引用）
    if (typeof SourceModels === 'undefined') console.error('[source-modal] SourceModels 未加载，检查 source-modal-models*.js');
    const modelPanel = typeof SourceModels !== 'undefined'
      ? SourceModels.create({ models, apiBase, src, isAdmin, isEdit })
      : { renderModels() {}, mergeFromApi() {}, bind() {} };
    const renderModels = modelPanel.renderModels;
    modelPanel.bind();
    modelPanel.renderModels();

    // Tab + 反代面板在 source-modal-relay.js；顶层 const 是全局词法绑定而非
    // window 属性，必须 typeof 判断标识符本身（window.X 恒为 undefined）
    if (isAdmin && typeof SourceRelayPanel !== 'undefined') {
      SourceRelayPanel.mountTabs({ models, apiBase, src, rows, isEdit,
        mergeModels: list => modelPanel.mergeFromApi(list) });
    } else if (isAdmin) {
      console.error('[source-modal] SourceRelayPanel 未加载，反代接口不可用；检查 source-modal-relay*.js');
      document.querySelectorAll('.src-tab').forEach(b => b.addEventListener('click', () => {
        if (b.dataset.pane === 'relay') App.flash('反代面板未加载，请刷新页面（Ctrl+F5）后重试', true);
      }));
    }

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
        // 限流状态码：留空由后端回落默认 429；填写则后端校验并归一化
        rate_limit_codes: (f.rate_limit_codes?.value || '').trim(),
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
          multiplier: (m.mult === undefined || m.mult === null) ? '' : m.mult,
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
