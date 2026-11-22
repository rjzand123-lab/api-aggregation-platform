/* ============================================================
   管理后台 · 「反代渠道」编辑弹窗（admin/relay.html 专用）
   职责：只管反代渠道的新增与编辑——选协议、登录/上传拿凭据、管理多账号、
         配模型与倍率、渠道级高级选项。
         完全不含普通源的字段（上游完整 URL / 限流码 / 走代理 / 模型映射等
         反代用不到的东西），也不再有「普通接口 / 反代接口」Tab。

   为什么独立（2026-11-22 拆分）：原来与普通源共用 SourceModal，
     用 relayOnly 开关在同一套 DOM 里隐藏普通面板。副作用是：
       · 反代页必须把普通面板的 required 控件 disabled 掉，否则它们
         display:none 后浏览器无法聚焦提示，原生校验静默拦住 submit
         （历史 bug：授权成功后点保存没反应）
       · 反代页要依赖「隐藏面板里的 name/base_url 输入框」来承载名称与 URL，
         协议切换时还得反向写入那些看不见的控件
     现在反代弹窗自己就是完整表单，名称/URL/凭据都在明面上，无隐藏依赖。

   保留的复用（都是无状态纯 UI）：source-modal-models（模型区）、
   source-modal-relay-*（协议面板）、source-modal-account-*（账号身份/签到）。

   依赖：common.js、api.js、admin-common.js、source-modal-relay.js、
         source-modal-relay-*.js、source-modal-account-*.js、source-modal-models.js
   ============================================================ */
'use strict';

const SourceModalRelayEntry = (() => {

  function buildHtml(p) {
    const { src, isEdit, rowHtml } = p;
    const v = s => (s === undefined || s === null) ? '' : s;
    const sec = (n, title, desc, body) => `
      <section class="fsec">
        <div class="fsec-h">
          <span class="fsec-n">${n}</span>
          <div class="fsec-t"><b>${title}</b>${desc ? `<span>${desc}</span>` : ''}</div>
        </div>
        ${body}
      </section>`;

    return `
      <div class="modal modal-src">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑反代渠道' : '新增反代渠道'}</h3>
        <div class="modal-sub">借用官方客户端的登录态转发，只对本渠道的反代密钥开放；凭据加密入库、永不回显。</div>
        <form id="src-form">

          ${sec(1, '渠道信息', '用于在列表中识别这个渠道', `
          <div class="fgrid">
            <div class="fld"><label>名称 <span class="fld-tip">选协议后自动带出，可改</span></label>
              <input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder="如：Trae 主账号" required>
            </div>
            <div class="fld"><label>优先级 <span class="fld-tip">数字越小越先用</span></label>
              <input type="number" name="priority" value="${v(src?.priority) || 100}">
            </div>
            <div class="fld"><label>模型分类 <span class="fld-tip">决定哪个档位的密钥可调用</span></label>
              <select name="tier">
                <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>免费模型（免费密钥可调）</option>
                <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中等模型（中等密钥可调）</option>
                <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级模型（高级密钥可调）</option>
                <option value="3" ${src && +src.tier === 3 ? 'selected' : ''}>付费模型（仅付费密钥可调）</option>
              </select>
            </div>
            <label class="fcheck"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该渠道</label>
          </div>`)}

          ${sec(2, '认证方式', '选协议后按提示登录/上传，凭据自动填入下方', `
          <div id="pane-relay"></div>`)}

          <div id="relay-ck-bar" style="display:none;flex-wrap:wrap;gap:8px;align-items:center;margin:10px 0 4px;padding:8px 10px;border:1px solid var(--line-soft);border-radius:9px;background:var(--bg-2);">
            <span class="hint" style="margin:0;font-weight:600;">账号操作</span>
            <button type="button" class="btn sm ghost" id="relay-credits-all" style="display:none;">一键查积分（全部账号）</button>
            <button type="button" class="btn sm primary" id="relay-checkin-all" style="display:none;">一键签到（全部账号）</button>
            <span class="hint" id="relay-checkin-all-tip" style="margin:0;display:none;"></span>
          </div>

          ${sec(3, '账号凭据', '可保存多个账号，每行一个；请求自动在账号间轮换', `
          <p class="hint" id="skey-acc-summary" style="display:none;"></p>
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost sm" id="skey-add">＋ 添加账号</button>`)}

          ${sec(4, '支持模型', '勾选 = 启用该模型', `
          <div class="mtool">
            <input type="text" id="models-input" placeholder="输入关键词过滤下方列表，或输入模型名（逗号分隔）后回车添加">
            <button type="button" class="btn ghost sm" id="models-add">添加</button>
            <button type="button" class="btn ghost sm" id="models-fetch">获取模型列表（含倍率）</button>
            <button type="button" class="btn ghost sm" id="relay-probe-inline" style="display:none;">实测思考档位</button>
            <button type="button" class="btn ghost sm" id="models-speed">一键测速</button>
          </div>
          ${isEdit ? '' : '<p class="fld-hint">为安全起见，需先保存该渠道，再重新打开编辑弹窗，才能从 API 获取模型列表。</p>'}
          <div id="models-tip" class="hint" style="display:none;"></div>
          <div id="relay-effort-tip" class="relay-tip" style="display:none;"></div>
          <div class="models-box" id="models-box"></div>`)}

          ${sec(5, '高级选项', '反代渠道专用，不填保持默认', `
          <div class="fgrid">
            <div class="fld"><label>thinking 参数 <span class="fld-tip">该上游是否接受 thinking</span></label>
              <select name="thinking_mode">
                <option value="0" ${!src || +(src.thinking_mode || 0) === 0 ? 'selected' : ''}>自动（模型名 deepseek 开头才发）</option>
                <option value="1" ${src && +(src.thinking_mode || 0) === 1 ? 'selected' : ''}>总是发送</option>
                <option value="2" ${src && +(src.thinking_mode || 0) === 2 ? 'selected' : ''}>从不发送</option>
              </select>
            </div>
            <div class="fld"><label>上下文预算 <span class="fld-tip">字符数，0 = 不裁剪</span></label>
              <input type="number" name="context_budget_chars" min="0" max="2000000" step="1000" value="${App.esc(v(src?.context_budget_chars) === '' ? 18000 : v(src?.context_budget_chars))}" placeholder="18000">
              <p class="fld-hint">发往上游前把消息裁到该字符数以内。Trae 实测约 2.3 万字符可过、2.5 万起报 4026，建议 18000。</p>
            </div>
            <div class="fld"><label>限流状态码 <span class="fld-tip">留空 = 仅 429</span></label>
              <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder="如 429,503">
            </div>
            <label class="fcheck wide"><input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''}> 走代理</label>
          </div>`)}

          <!-- 反代渠道不暴露、但保存时后端仍需要的字段：保持既有值原样回传 -->
          <input type="hidden" name="base_url" value="${App.esc(v(src?.base_url))}">
          <input type="hidden" name="balance_url" value="${App.esc(v(src?.balance_url))}">
          <!-- 模型映射：反代渠道用不到，原样保留避免保存时被清空 -->
          <input type="hidden" name="model_map" value="${App.esc(v(src?.model_map))}">
          <input type="hidden" name="model_aliases" value="${App.esc(v(src?.model_aliases))}">
          <input type="hidden" name="extra_headers" value="${App.esc(v(src?.extra_headers))}">
          <input type="hidden" name="protocol" value="${App.esc(v(src?.protocol || ''))}">

        </form>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="submit" form="src-form" class="btn primary">保存</button>
        </div>
      </div>`;
  }

  /** 账号凭据行（反代：含账号身份/积分/查积分控件） */
  function accountRowHtml(k, i) {
    const v = s => (s === undefined || s === null) ? '' : s;
    return `
      <div class="skey-row" data-idx="${i}" data-account-key="${App.esc(v(k.account_key))}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="凭据 JSON（登录/上传后自动填入，保存时加密）"
               value="${App.esc(v(k.key_value))}">
        <span class="skey-meta" style="display:none;">
          <span class="skey-acc" data-acc data-fallback="${App.esc(v(k.account))}"></span>
          <span class="skey-credit" data-credit data-credit-json="${App.esc(k.credits ? JSON.stringify(k.credits) : '')}"></span>
          <button type="button" class="btn sm ghost skey-credit-btn" data-credit-btn
                  title="用本行凭据查询该账号的剩余积分（不消耗额度）">查积分</button>
          <span class="skey-credit-detail" data-credit-detail style="display:none;"></span>
        </span>
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`;
  }

  /**
   * 打开弹窗
   * @param opts {src, onSaved}
   */
  function open(opts) {
    const src = opts.src || null;
    const isEdit = !!src;
    const onSaved = opts.onSaved;
    const apiBase = '/api/admin.php';

    const rows = (src?.keys && src.keys.length)
      ? src.keys
      : [{ id: 0, note: '', key_value: '', enabled: true }];
    const rowHtml = rows.map((k, i) => accountRowHtml(k, i)).join('');

    // 模型状态
    let models = [];
    const srcMeta = (src && typeof src.model_meta === 'object') ? (src.model_meta || {}) : {};
    const aliasMap = App.jsonObj(src?.model_aliases);
    try {
      (JSON.parse(src?.models || '[]') || []).forEach(id => {
        const m = srcMeta[id] || {};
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
          alias: aliasMap[id] || aliasMap[String(id).toLowerCase()] || '',
          on: true,
          vis: App.arr(src?.vision_models).indexOf(id) !== -1,
          mult: (m.multiplier === undefined || m.multiplier === null) ? null : m.multiplier,
          thinkingMode: +(m.thinking_mode || 0),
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
    } catch (e) { /* 模型列表损坏时按空处理 */ }

    const close = App.modal(buildHtml({ src, isEdit, rowHtml }), false);

    // ---- 账号行的增删 ----
    const bindSkeyRow = el => el.querySelector('.skey-del')?.addEventListener('click', () => {
      el.remove();
      if (typeof SourceAccountInfo !== 'undefined') SourceAccountInfo.refresh();
    });
    document.querySelectorAll('.skey-row').forEach(bindSkeyRow);
    document.getElementById('skey-add').addEventListener('click', () => {
      const list = document.getElementById('skey-list');
      const div = document.createElement('div');
      div.innerHTML = accountRowHtml({ note: '', key_value: '', enabled: true }, 0);
      const el = div.firstElementChild;
      list.appendChild(el);
      bindSkeyRow(el);
      if (typeof SourceAccountInfo !== 'undefined') {
        SourceAccountInfo.bindRow(el);
        SourceAccountInfo.refresh();
      }
    });

    // ---- 账号身份 / 一键签到 ----
    if (typeof SourceAccountInfo !== 'undefined') {
      document.querySelectorAll('.skey-row').forEach(el => SourceAccountInfo.bindRow(el));
      SourceAccountInfo.mount(src?.protocol || '', src ? src.id : 0);
    }
    if (typeof SourceAccountBulk !== 'undefined') {
      SourceAccountBulk.init({ srcId: src ? src.id : 0, protocol: src?.protocol || '', apiBase });
    }

    // ---- 模型区（无状态渲染模块复用）----
    const modelPanel = (typeof SourceModels !== 'undefined')
      ? SourceModels.create({ models, apiBase, src, isAdmin: true, isEdit })
      : { renderModels() {}, mergeFromApi() {}, bind() {} };
    modelPanel.bind();
    modelPanel.renderModels();

    // ---- 反代协议面板：直接挂载（本弹窗没有普通面板，不需要 Tab）----
    if (typeof SourceRelayPanel !== 'undefined') {
      SourceRelayPanel.mountInline({
        models, apiBase, src, rows, isEdit,
        mergeModels: list => modelPanel.mergeFromApi(list),
      });
    } else {
      console.error('[source-modal-relayentry] SourceRelayPanel 未加载，检查 source-modal-relay*.js');
      App.flash('反代面板未加载，请刷新页面（Ctrl+F5）后重试', true);
    }

    // ---- 提交 ----
    document.getElementById('src-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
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
      if (!keys.length) { App.flash('至少填写一个账号凭据', true); return; }
      try {
        const body = {
          id: src ? src.id : 0,
          name: fld('name').value.trim(),
          priority: +fld('priority').value,
          tier: +fld('tier').value,
          base_url: fld('base_url').value.trim(),
          protocol: fld('protocol').value,
          keys,
          balance_url: fld('balance_url').value.trim(),
          models: models.filter(m => m.on).map(m => m.id),
          vision_models: models.filter(m => m.on && m.vis).map(m => m.id),
          model_map: fld('model_map').value,
          model_aliases: Object.fromEntries(
            models.filter(m => m.on && m.alias && m.alias !== m.id).map(m => [m.id, m.alias])),
          extra_headers: fld('extra_headers').value,
          use_proxy: fld('use_proxy').checked ? 1 : 0,
          rate_limit_codes: (fld('rate_limit_codes')?.value || '').trim(),
          thinking_mode: +(fld('thinking_mode')?.value || 0),
          context_budget_chars: (() => {
            const el = fld('context_budget_chars');
            const raw = el ? String(el.value).trim() : '';
            const n = raw === '' ? 18000 : parseInt(raw, 10);
            return Number.isFinite(n) && n >= 0 ? n : 18000;
          })(),
          status: fld('status').checked ? 1 : 0,
          model_meta: Object.fromEntries(models.map(m => [m.id, {
            is_free: m.meta.free ? 1 : 0,
            vision: (m.vis || m.meta.vision) ? 1 : 0,
            coding: m.meta.coding ? 1 : 0,
            chat: m.meta.chat ? 1 : 0,
            speed_ms: m.meta.speed_ms || 0,
            coding_ref: m.meta.coding_ref || '',
            coding_ref_note: m.meta.coding_ref_note || '',
            multiplier: (m.mult === undefined || m.mult === null) ? '' : m.mult,
            thinking_mode: m.thinkingMode || 0,
            ...(typeof ModelCapabilityUI !== 'undefined' ? ModelCapabilityUI.toPayload(m.cap) : {}),
            effort_json: m.effortByFunction
              ? { by_function: m.effortByFunction, options: Array.isArray(m.effortOptions) ? m.effortOptions : [] }
              : (Array.isArray(m.effortOptions) && m.effortOptions.length ? { options: m.effortOptions } : null),
          }])),
        };
        const r = await Api.call(apiBase + '?route=source_save', { method: 'POST', body, csrf: true });
        close();
        if (r && Array.isArray(r.warnings) && r.warnings.length) {
          App.flash('已保存。注意：' + r.warnings.join('；'));
        } else {
          App.flash('已保存');
        }
        if (onSaved) onSaved();
      } catch (err) { App.flash(err.message, true); }
    });
  }

  return { open };
})();
