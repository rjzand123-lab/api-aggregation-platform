/* ============================================================
   管理后台 · 「普通接口」源编辑弹窗（admin/sources.html 专用）
   职责：只管普通上游源（OpenAI 兼容 / Anthropic Messages）的新增与编辑。
         没有任何反代渠道的概念：不带 Tab、不带凭据 JSON、不带账号/签到，
         也不加载 source-modal-relay-*.js 那一大堆反代面板模块。

   为什么和反代弹窗彻底分开（2026-11-22）：
     原来两页共用 SourceModal，靠 relayOnly / hideRelay 两个开关在**同一套
     逻辑**里分叉。后果是改普通源要小心别弄坏反代面板、改反代要顾及普通源
     的 required 校验（反代页必须把普通面板的控件 disabled 掉才不会静默拦
     保存），两边的概念与副作用互相牵扯。现在：
       source-modal-resource.js  ← 本文件：普通源（含模型/别名/高级选项）
       source-modal-relayentry.js ← 反代渠道：只关心协议/凭据/账号
     各自独立的 DOM、独立的事件、独立提交，互不影响。

   共用部分（都是无状态纯 UI，复用不算耦合）：
     source-modal-models.js     模型列表渲染/获取/测速
     model-capability-ui.js     模型能力字段
     source-modal-account-*     仅反代用，本文件不加载

   依赖：common.js（App.esc/modal/flash/jsonObj）、api.js、admin-common.js、
         source-modal-models.js、model-capability-ui.js
   ============================================================ */
'use strict';

const SourceModalResource = (() => {

  /** 普通源的密钥行（不需要反代那种账号/积分/查余额控件） */
  function keyRowHtml(k, i, isAdmin) {
    const v = s => (s === undefined || s === null) ? '' : s;
    const ph = isAdmin ? '该服务商的 API Key' : '该服务商给你的 API Key';
    return `
      <div class="skey-row" data-idx="${i}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="${App.esc(ph)}" value="${App.esc(v(k.key_value))}">
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`;
  }

  /** 弹窗 HTML（普通源专属，无 Tab、无反代字段） */
  function buildHtml(p) {
    const { src, isEdit, isAdmin, rowHtml } = p;
    const v = s => (s === undefined || s === null) ? '' : s;
    const sec = (n, title, desc, body) => `
      <section class="fsec">
        <div class="fsec-h">
          <span class="fsec-n">${n}</span>
          <div class="fsec-t"><b>${title}</b>${desc ? `<span>${desc}</span>` : ''}</div>
        </div>
        ${body}
      </section>`;
    const tierField = `
      <div class="fld"><label>模型分类 <span class="fld-tip">决定哪个档位的密钥可调用</span></label>
        <select name="tier">
          <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>免费模型（免费密钥可调）</option>
          <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中等模型（中等密钥可调）</option>
          <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级模型（高级密钥可调）</option>
          <option value="3" ${src && +src.tier === 3 ? 'selected' : ''}>付费模型（仅付费密钥可调）</option>
          <option value="4" ${src && +src.tier === 4 ? 'selected' : ''}>反代（仅反代密钥可调）</option>
        </select>
      </div>`;

    return `
      <div class="modal modal-src">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑 API 源' : '新增 API 源'}</h3>
        <div class="modal-sub">普通上游接口：一个源可配多个密钥，请求时随机起始、失败自动切换下一个。</div>
        <form id="src-form">

          ${sec(1, '基本信息', '用于在列表中识别这个源', `
          <div class="fgrid">
            <div class="fld"><label>名称</label><input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder=" " required>
              <p class="fld-hint">如：日日新 / DeepSeek 官方</p></div>
            <div class="fld"><label>优先级 <span class="fld-tip">数字越小越先用</span></label><input type="number" name="priority" value="${v(src?.priority) || 100}" placeholder=" "></div>
            ${isAdmin ? tierField : ''}
            <div class="fld"><label>上游协议</label>
              <select name="protocol">
                <option value="openai" ${!src || (src.protocol || 'openai') === 'openai' ? 'selected' : ''}>OpenAI 兼容（/chat/completions）</option>
                <option value="anthropic" ${src?.protocol === 'anthropic' ? 'selected' : ''}>Anthropic Messages（/v1/messages）</option>
              </select>
            </div>
            <label class="fcheck"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该源</label>
          </div>`)}

          ${sec(2, '连接配置', '上游地址与网络选项', `
          <div class="fgrid">
            <div class="fld wide"><label>上游完整 URL <span class="fld-tip">必须含接口路径</span></label>
              <input type="text" name="base_url" value="${App.esc(v(src?.base_url))}" placeholder=" " required>
              <p class="fld-hint">如 https://api.deepseek.com/v1/chat/completions</p>
            </div>
            <div class="fld"><label>余额查询 URL <span class="fld-tip">可选</span></label>
              <input type="text" name="balance_url" value="${App.esc(v(src?.balance_url))}" placeholder=" ">
              <p class="fld-hint">如 https://api.deepseek.com/user/balance</p>
            </div>
            <div class="fld"><label>限流状态码 <span class="fld-tip">留空 = 仅 429</span></label>
              <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder=" ">
              <p class="fld-hint">如 429,503。该源返回这些状态码时视为「限流」：该密钥冷却 60 秒并自动换下一个密钥重试。</p>
            </div>
            <div class="fld"><label>额度耗尽状态码 <span class="fld-tip">留空 = 仅 402</span></label>
              <input type="text" name="quota_exhausted_codes" value="${App.esc(v(src?.quota_exhausted_codes))}" placeholder=" ">
              <p class="fld-hint">如 402,403。每日额度用完时上游返回的状态码。命中后该密钥冷却到下面的「额度刷新整点」，
                期间直接越过；所有密钥都不可用时对客户端返回 429。</p>
            </div>
            <div class="fld"><label>额度耗尽关键词 <span class="fld-tip">留空 = 内置一组</span></label>
              <input type="text" name="quota_reset_keywords" value="${App.esc(v(src?.quota_reset_keywords))}" placeholder=" ">
              <p class="fld-hint">如 insufficient_quota,额度已用完。响应体命中这些词（逗号分隔）也判定为额度耗尽。各家文案不统一，
                建议按本渠道实际返回填写；留空用内置清单。</p>
            </div>
            <div class="fld"><label>额度刷新整点 <span class="fld-tip">0-23，默认 0 = 零点</span></label>
              <input type="number" name="quota_reset_hour" min="0" max="23" step="1"
                     value="${App.esc(v(src?.quota_reset_hour) === '' ? 0 : v(src?.quota_reset_hour))}" placeholder=" ">
              <p class="fld-hint">魔塔社区这类「每日额度」渠道在此填刷新时刻。额度耗尽后冷却到该时刻自动恢复；
                各渠道刷新时间不同，所以按源单独设置。</p>
            </div>
            <label class="fcheck wide"><input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''}> 走代理 <span class="fld-hint" style="margin:0">该源国内无法直连时，经全局代理转发</span></label>
          </div>`)}

          ${sec(3, '上游密钥', '可配多个，按顺序主备自动切换', `
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost sm" id="skey-add">＋ 添加密钥</button>`)}

          ${sec(4, '支持模型', '勾选 = 启用该模型；填「别名」= 多个源合成一个对外名', `
          <div class="mtool">
            <input type="text" id="models-input" placeholder="输入关键词过滤下方列表，或输入模型名（逗号分隔）后回车添加">
            <button type="button" class="btn ghost sm" id="models-add">添加</button>
            <button type="button" class="btn ghost sm" id="models-fetch">获取模型列表</button>
            <button type="button" class="btn ghost sm" id="models-speed">一键测速</button>
          </div>
          <p class="fld-hint">别名（可选）：给模型起一个对外统一的名字。多个源填<strong>同一个别名</strong>就自动组成故障转移组——
            客户端只用这个别名请求，某一条的密钥被限流/额度用满时，自动切到另一条。留空则按原名请求，行为不变。</p>
          ${isEdit ? '' : '<p class="fld-hint">为安全起见，需先保存该源，再重新打开编辑弹窗，才能从 API 获取模型列表。</p>'}
          <div id="models-tip" class="hint" style="display:none;"></div>
          <div class="models-box" id="models-box"></div>`)}

          ${sec(5, '高级选项', '不填保持默认', `
          <div class="fgrid">
            <div class="fld"><label>模型映射 <span class="fld-tip">JSON 对象，可选</span></label>
              <textarea name="model_map" placeholder=" ">${App.esc(v(src?.model_map))}</textarea>
              <p class="fld-hint">如 {"glm-4":"glm-4.7-flash"}</p>
            </div>
            <div class="fld"><label>附加请求头 <span class="fld-tip">JSON 对象，可选</span></label>
              <textarea name="extra_headers" placeholder=" ">${App.esc(v(src?.extra_headers))}</textarea>
              <p class="fld-hint">如 {"X-Api-Key":"sk-xxx"}</p>
            </div>
            <div class="fld"><label>上下文预算 <span class="fld-tip">字符数，0 = 不裁剪</span></label>
              <input type="number" name="context_budget_chars" min="0" max="2000000" step="1000" value="${App.esc(v(src?.context_budget_chars))}" placeholder=" ">
              <p class="fld-hint">留空 = 不裁剪</p>
            </div>
            <div class="fld"><label>会话粘性 <span class="fld-tip">同一对话固定用同一密钥</span></label>
              <select name="session_affinity">
                <option value="-1" ${!src || +(src.session_affinity ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                <option value="1" ${src && +src.session_affinity === 1 ? 'selected' : ''}>开启</option>
                <option value="0" ${src && +src.session_affinity === 0 ? 'selected' : ''}>关闭</option>
              </select>
              <p class="fld-hint">把同一段对话<b>钉死在同一把密钥</b>上：首次请求随机挑一把，之后该对话只用它；
                它暂时不可用时宁可让客户端重试，也不换账号（换账号是上游风控要识别的特征）。</p>
            </div>
            <div class="fld"><label>密钥独占 <span class="fld-tip">忙的密钥先不用</span></label>
              <select name="key_exclusive">
                <option value="-1" ${!src || +(src.key_exclusive ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                <option value="1" ${src && +src.key_exclusive === 1 ? 'selected' : ''}>开启</option>
                <option value="0" ${src && +src.key_exclusive === 0 ? 'selected' : ''}>关闭</option>
              </select>
              <p class="fld-hint">某密钥正在处理请求时，其它请求越过它改用别的密钥（避免单账号额度被瞬间打满）。</p>
            </div>
          </div>`)}

        </form>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="submit" form="src-form" class="btn primary">保存</button>
        </div>
      </div>`;
  }

  /**
   * 打开弹窗
   * @param opts {src, isAdmin(default true), onSaved}
   */
  function open(opts) {
    const src = opts.src || null;
    const isEdit = !!src;
    const isAdmin = opts.isAdmin !== false;
    const apiBase = isAdmin ? '/api/admin.php' : '/api/user.php';
    const onSaved = opts.onSaved;

    const rows = (src?.keys && src.keys.length)
      ? src.keys
      : [{ id: 0, note: '', key_value: '', enabled: true }];
    const rowHtml = rows.map((k, i) => keyRowHtml(k, i, isAdmin)).join('');

    // 模型状态（含模块 F 的别名回填）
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
    } catch (e) { /* 模型列表损坏时按空处理，不阻塞弹窗 */ }

    const close = App.modal(buildHtml({ src, isEdit, isAdmin, rowHtml }), false);

    // ---- 密钥行的增删 ----
    const bindSkeyRow = el => el.querySelector('.skey-del')?.addEventListener('click', () => el.remove());
    document.querySelectorAll('.skey-row').forEach(bindSkeyRow);
    document.getElementById('skey-add').addEventListener('click', () => {
      const list = document.getElementById('skey-list');
      const div = document.createElement('div');
      div.innerHTML = keyRowHtml({ note: '', key_value: '', enabled: true }, 0, isAdmin);
      const el = div.firstElementChild;
      list.appendChild(el);
      bindSkeyRow(el);
    });

    // ---- 模型列表（复用无状态渲染模块）----
    const modelPanel = (typeof SourceModels !== 'undefined')
      ? SourceModels.create({ models, apiBase, src, isAdmin, isEdit })
      : { renderModels() {}, mergeFromApi() {}, bind() {} };
    modelPanel.bind();
    modelPanel.renderModels();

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
      if (!keys.length) { App.flash('至少填写一个上游密钥', true); return; }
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
          // 模块 F：别名表（只提交启用且有别名的模型）
          model_aliases: Object.fromEntries(
            models.filter(m => m.on && m.alias && m.alias !== m.id).map(m => [m.id, m.alias])),
          extra_headers: fld('extra_headers').value,
          use_proxy: fld('use_proxy').checked ? 1 : 0,
          rate_limit_codes: (fld('rate_limit_codes')?.value || '').trim(),
          quota_exhausted_codes: (fld('quota_exhausted_codes')?.value || '').trim(),
          quota_reset_keywords: (fld('quota_reset_keywords')?.value || '').trim(),
          quota_reset_hour: (() => {
            const el = fld('quota_reset_hour');
            const n = el ? parseInt(String(el.value).trim(), 10) : 0;
            return Number.isFinite(n) && n >= 0 && n <= 23 ? n : 0;
          })(),
          // thinking_mode 不再由弹窗设置（2026-11-23 第 12 条）：
          // 思考形态已由自动逻辑接管——保存源时后台会异步探测该源认哪种
          // 思考字段（thinking_probe.go），探测结论缓存 24h，请求时由
          // thinking_intent.go 的语义层按结论渲染。手工下拉与自动结论冲突时
          // 只会让人以为「设置了没生效」，因此移除；既有值原样回传保留。
          thinking_mode: +(src?.thinking_mode || 0),
          // 上下文预算：空 = 0（不裁剪），**不再回填 18000**
          //
          // 2026-11-24 修复「清空保存后重开又变回 18000」：
          // 原来空值一律回填 18000，等于管理员的「清空」动作永远不生效——
          // 保存后库里有值，下次打开弹窗又看到 18000，看起来像清理失败。
          //
          // 为什么默认不给 18000：字符预算完全取决于上游实际能收多少，
          // 各家差别很大，凭空设一个数会让短上下文的上游被截断、长上下文的
          // 上游被白白浪费。留空/0 = 不裁剪，由上游自己决定，这才是正确的
          // 默认行为；发现问题时管理员再手工填。
          context_budget_chars: (() => {
            const el = fld('context_budget_chars');
            const raw = el ? String(el.value).trim() : '';
            if (raw === '') return 0;
            const n = parseInt(raw, 10);
            return Number.isFinite(n) && n >= 0 ? n : 0;
          })(),
          status: fld('status').checked ? 1 : 0,
          session_affinity: +((fld('session_affinity') || {}).value ?? -1),
          key_exclusive: +((fld('key_exclusive') || {}).value ?? -1),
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
        if (isAdmin) body.tier = +fld('tier').value;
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
