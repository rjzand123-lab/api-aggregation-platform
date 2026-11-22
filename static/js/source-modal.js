/* ============================================================
   API聚合网站 · API源编辑弹窗（管理后台 / 个人中心共用）
    mode: 'admin' → /api/admin.php，显示模型分类（tier）
          'user'  → /api/user.php，不显示分类（自有源固定 tier=2）
    调用：SourceModal.open({ src, mode, onSaved })
    文件名说明：改版后改日期后缀（不用 ?v=），规避 12h 静态缓存拿不到新 JS。
    ============================================================ */
'use strict';

const SourceModal = (() => {

  function open(opts) {
    const { src = null, mode = 'admin', onSaved } = opts;
    // relayOnly：反代专用弹窗（admin/relay.html）——不渲染普通面板/Tab，只留反代需要的字段
    const relayOnly = !!opts.relayOnly;
    // hideRelay：从「API 源」页打开时隐藏反代 Tab（反代渠道已迁到独立页面管理）
    const isEdit = !!src;
    const isAdmin = mode === 'admin';
    const apiBase = isAdmin ? '/api/admin.php' : '/api/user.php';
    const v = s => (s === undefined || s === null) ? '' : s;
    const rows = (src?.keys && src.keys.length) ? src.keys : [{ id: 0, note: '', key_value: '', enabled: true }];
    // WorkBuddy 渠道要整份凭据 JSON（含 refreshToken 才能自动续期），不是单个 Key
    const keyPlaceholder = relayOnly
      ? '凭据 JSON（上传/登录后自动填入，保存时加密）'
      : (isAdmin
          ? (src?.protocol === 'workbuddy'
              ? 'WorkBuddy 凭据 JSON：{"accessToken":"...","refreshToken":"...","uid":"...","domain":"www.workbuddy.ai","enterpriseId":""}'
              : '该服务商的 API Key')
          : '该服务商给你的 API Key');
    const rowHtml = rows.map((k, i) => `
      <div class="skey-row" data-idx="${i}" data-account-key="${App.esc(v(k.account_key))}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="${App.esc(keyPlaceholder)}" value="${App.esc(v(k.key_value))}">
        <span class="skey-meta" style="display:none;">
          <span class="skey-acc" data-acc data-fallback="${App.esc(v(k.account))}"></span>
          <span class="skey-credit" data-credit data-credit-json="${App.esc(k.credits ? JSON.stringify(k.credits) : '')}"></span>
          <button type="button" class="btn sm ghost skey-credit-btn" data-credit-btn
                  title="用本行凭据查询该账号的剩余积分（不消耗额度）">查积分</button>
          <span class="skey-credit-detail" data-credit-detail style="display:none;"></span>
        </span>
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`).join('');
    // 模型列表状态：{ id, on(启用), vis(多模态), meta:{free,coding,chat,speed_ms} }
    let models = [];
    const srcMeta = (src && typeof src.model_meta === 'object') ? (src.model_meta || {}) : {};
    try {
      (JSON.parse(src?.models || '[]') || []).forEach(id => {
        const m = srcMeta[id] || {};
        // 读回已落库的档位声明（导入/手工写入的 effort_json），否则重开弹窗看不到「思考」标记
        let ej = null;
        if (m.effort_json) {
          if (typeof m.effort_json === 'string') {
            try { ej = JSON.parse(m.effort_json); } catch (e) { ej = null; }
          } else if (typeof m.effort_json === 'object') {
            ej = m.effort_json;
          }
        }
        models.push({
          id: String(id),
          on: true,
          vis: App.arr(src?.vision_models).indexOf(id) !== -1,
          // 编辑既有源：后端 model_meta_for_source 会带 multiplier，必须读回 m.mult
          mult: (m.multiplier === undefined || m.multiplier === null) ? null : m.multiplier,
          // thinking 注入覆盖（0跟随源/1注入/2不注入）：模型级优先于源级
          thinkingMode: +(m.thinking_mode || 0),
          // 模型能力（窗口/输出上限/工具/上下文模式）：编辑时回填，保存时随 model_meta 提交
          cap: (typeof ModelCapabilityUI !== 'undefined') ? ModelCapabilityUI.fromMeta(m) : {},
          reasoning: !!(ej && (Array.isArray(ej.options) || ej.by_function)),
          effortOptions: (ej && Array.isArray(ej.options)) ? ej.options : [],
          effortByFunction: (ej && ej.by_function && typeof ej.by_function === 'object') ? ej.by_function : null,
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
    const close = App.modal(SourceModalView.build({ src, isEdit, isAdmin, hideRelay: opts.hideRelay, relayOnly, rowHtml }), false);

    // 多密钥行：添加 / 删除
    document.getElementById('skey-add').addEventListener('click', () => {
      const list = document.getElementById('skey-list');
      const div = document.createElement('div');
      div.className = 'skey-row';
      // 动态新增的凭据行同样带账号标签位（反代源保存后才由后端补 account，
      // 未保存时按输入内容即时解析，见 SourceAccountLabel）
      div.innerHTML = '<input type="text" class="skey-note" placeholder="备注（主账号/备用）">'
        + '<input type="text" class="skey-val" placeholder="' + App.esc(keyPlaceholder) + '">'
        + '<span class="skey-meta" style="display:none;">'
        + '<span class="skey-acc" data-acc data-fallback=""></span>'
        + '<span class="skey-credit" data-credit data-credit-json=""></span>'
        + '<button type="button" class="btn sm ghost skey-credit-btn" data-credit-btn'
        + ' title="用本行凭据查询该账号的剩余积分（不消耗额度）">查积分</button>'
        + '<span class="skey-credit-detail" data-credit-detail style="display:none;"></span></span>'
        + '<label class="skey-en"><input type="checkbox" class="skey-on" checked>启用</label>'
        + '<button type="button" class="btn sm danger skey-del">删除</button>';
      list.appendChild(div);
      bindSkeyRow(div);
      if (typeof SourceAccountInfo !== 'undefined') {
        SourceAccountInfo.bindRow(div);
        SourceAccountInfo.refresh();
      }
    });
    const bindSkeyRow = el => el.querySelector('.skey-del')?.addEventListener('click', () => {
      el.remove();
      // 删掉一行后同步账号汇总，避免汇总还挂着已删除的账号
      if (typeof SourceAccountInfo !== 'undefined') SourceAccountInfo.refresh();
    });
    document.querySelectorAll('.skey-row').forEach(bindSkeyRow);
    // 反代凭据行显示账号身份与积分（Trae 账号名/UID、WorkBuddy uid·域名），
    // 未展开「账号凭据」时也能在标题下看到当前有几个号
    if (typeof SourceAccountInfo !== 'undefined') SourceAccountInfo.mount(src?.protocol || '', src ? src.id : 0);
    // 账号凭据上方的「一键签到（全部账号）」；新增渠道 srcId=0 时点击会提示先保存
    if (typeof SourceAccountBulk !== 'undefined') {
      SourceAccountBulk.init({ srcId: src ? src.id : 0, protocol: src?.protocol || '', apiBase });
    }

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
      SourceRelayPanel.mountTabs({ models, apiBase, src, rows, isEdit, relayOnly,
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
      // 统一走 elements.namedItem 明确取控件，不依赖 form 的命名属性覆盖行为
      // （HTMLFormElement 的 [LegacyOverrideBuiltIns] 会让 f.name 返回同名 input，
      //  虽可用但不够显式，且与内置属性同名的字段容易踩坑）。
      // 反代 Tab 会把普通面板里的控件置 disabled，disabled 元素仍在 elements 里、
      // .value/.checked 依然可读，故本弹窗手工组装 body 的链路不受影响。
      const fld = n => f.elements.namedItem(n);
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
      // 整个组装 + 提交都包在 try 里：任何异常都要给出可见提示，杜绝静默失败
      try {
        const body = {
          id: src ? src.id : 0,
          name: fld('name').value.trim(),
          priority: +fld('priority').value,
          base_url: fld('base_url').value.trim(),
          protocol: fld('protocol').value,
          keys,
          balance_url: fld('balance_url').value.trim(),
          models: models.filter(m => m.on).map(m => m.id),
          vision_models: models.filter(m => m.on && m.vis).map(m => m.id),
          model_map: fld('model_map').value,
          extra_headers: fld('extra_headers').value,
          use_proxy: fld('use_proxy').checked ? 1 : 0,
          // 限流状态码：留空由后端回落默认 429；填写则后端校验并归一化
          rate_limit_codes: (fld('rate_limit_codes')?.value || '').trim(),
          // thinking 参数开关（0自动/1总是/2从不）：严格校验 thinking 的上游选「从不」
          thinking_mode: +(fld('thinking_mode')?.value || 0),
          // 上下文预算（字符）：0=不裁剪；留空按 18000 提交，后端再做范围校验
          context_budget_chars: (() => {
            const el = fld('context_budget_chars');
            const raw = el ? String(el.value).trim() : '';
            const n = raw === '' ? 18000 : parseInt(raw, 10);
            return Number.isFinite(n) && n >= 0 ? n : 18000;
          })(),
          status: fld('status').checked ? 1 : 0,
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
            // 思考档位声明：优先按 function 分组的原始声明，否则退化为合并档位集合。
            // 都为空则传 null（后端保留既有值），不清空已导入的配置。
            thinking_mode: m.thinkingMode || 0,
            // 模型能力（docs/MODEL_QUALITY_GUARD_DESIGN.md 8.4）：null=未知，后端存 NULL
            ...(typeof ModelCapabilityUI !== 'undefined' ? ModelCapabilityUI.toPayload(m.cap) : {}),
            effort_json: m.effortByFunction
              ? { by_function: m.effortByFunction, options: Array.isArray(m.effortOptions) ? m.effortOptions : [] }
              : (Array.isArray(m.effortOptions) && m.effortOptions.length ? { options: m.effortOptions } : null),
          }])),
        };
        if (isAdmin) body.tier = +fld('tier').value;
        await Api.call(apiBase + '?route=source_save', { method: 'POST', body, csrf: true });
        close();
        App.flash('已保存');
        if (onSaved) onSaved();
      } catch (err) { App.flash(err.message, true); }
    });
  }

  return { open };
})();
