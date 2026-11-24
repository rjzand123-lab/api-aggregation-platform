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
              <input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder=" " required>
              <p class="fld-hint">如：Trae 主账号</p>
            </div>
            <div class="fld"><label>优先级 <span class="fld-tip">数字越小越先用</span></label>
              <input type="number" name="priority" value="${v(src?.priority) || 100}" placeholder=" ">
            </div>
            <div class="fld"><label>模型分类 <span class="fld-tip">决定哪个档位的密钥可调用</span></label>
              <select name="tier">
                <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>免费模型（免费密钥可调）</option>
                <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中等模型（中等密钥可调）</option>
                <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级模型（高级密钥可调）</option>
                <option value="3" ${src && +src.tier === 3 ? 'selected' : ''}>付费模型（仅付费密钥可调）</option>
                <option value="4" ${src && +src.tier === 4 ? 'selected' : ''}>反代（仅反代密钥可调）</option>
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
            <button type="button" class="btn ghost sm" id="models-fetch">获取模型列表</button>
            <button type="button" class="btn ghost sm" id="relay-probe-inline" style="display:none;">实测思考档位</button>
            <button type="button" class="btn ghost sm" id="models-speed">一键测速</button>
          </div>
          ${isEdit ? '' : '<p class="fld-hint">为安全起见，需先保存该渠道，再重新打开编辑弹窗，才能从 API 获取模型列表。</p>'}
          <div id="models-tip" class="hint" style="display:none;"></div>
          <div id="relay-effort-tip" class="relay-tip" style="display:none;"></div>
          <div class="models-box" id="models-box"></div>`)}

          ${sec(5, '高级选项', '反代渠道专用，不填保持默认', `
          <div class="fgrid">

            <div class="fld"><label>上下文预算 <span class="fld-tip">字符数，0 = 不裁剪</span></label>
              <input type="number" name="context_budget_chars" min="0" max="2000000" step="1000" value="${App.esc(v(src?.context_budget_chars))}" placeholder=" ">
              <p class="fld-hint">留空 = 不裁剪</p>
              <p class="fld-hint">发往上游前把消息裁到该字符数以内。Trae 实测约 2.3 万字符可过、2.5 万起报 4026，建议 18000。</p>
            </div>
            <div class="fld"><label>限流状态码 <span class="fld-tip">留空 = 仅 429</span></label>
              <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder=" ">
              <p class="fld-hint">如 429,503</p>
            </div>
            <!-- 额度耗尽识别（2026-11-24 补齐）
                 反代渠道正是最容易撞「每日额度用完」的形态（WorkBuddy 一天有上限），
                 但原来只有普通 API 源弹窗有这三项、反代弹窗没有提交 →
                 保存时这三个字段被后端跳过，界面显示旧值，看起来像「改了没生效」。
                 现在两个弹窗的字段集合保持一致。 -->
            <div class="fld"><label>额度耗尽状态码 <span class="fld-tip">留空 = 仅 402</span></label>
              <input type="text" name="quota_exhausted_codes" value="${App.esc(v(src?.quota_exhausted_codes))}" placeholder=" ">
              <p class="fld-hint">如 402,403</p>
              <p class="fld-hint">每日额度用完时上游返回的状态码。命中后该密钥冷却到「额度刷新整点」，期间直接越过。</p>
            </div>
            <div class="fld"><label>额度耗尽关键词 <span class="fld-tip">留空 = 内置一组</span></label>
              <input type="text" name="quota_reset_keywords" value="${App.esc(v(src?.quota_reset_keywords))}" placeholder=" ">
              <p class="fld-hint">如 insufficient_quota,额度已用完</p>
              <p class="fld-hint">响应体命中这些词也判定为额度耗尽。各家文案不统一，建议按本渠道实际返回填写。</p>
            </div>
            <div class="fld"><label>额度刷新整点 <span class="fld-tip">0-23，默认 0 = 零点</span></label>
              <input type="number" name="quota_reset_hour" min="0" max="23" step="1"
                     value="${App.esc(v(src?.quota_reset_hour) === '' ? 0 : v(src?.quota_reset_hour))}" placeholder=" ">
              <p class="fld-hint">每日额度渠道在此填刷新时刻，额度耗尽后冷却到该时刻自动恢复。</p>
            </div>
            <label class="fcheck wide"><input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''}> 走代理</label>
          </div>

          <!-- 防风控与省额度（第 14 条）
               这两项默认「跟随全局设置」，可在全局路由设置里统一打开，
               也可以只给某条渠道单独开关（WorkBuddy 这类每日限额渠道建议打开）。
               两者可同时生效：
                 · 会话粘性 → 同一段对话始终用同一账号（风控看到的是稳定账号）
                 · 密钥独占 → 某账号正在处理请求时，其它请求直接越过它（不并发打爆） -->
          <div class="fgrid" style="margin-top:10px;">
            <div class="fld">
              <label>会话粘性 <span class="fld-tip">同一对话固定用同一密钥</span></label>
              <select name="session_affinity">
                <option value="-1" ${!src || +(src.session_affinity ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                <option value="1" ${src && +src.session_affinity === 1 ? 'selected' : ''}>开启</option>
                <option value="0" ${src && +src.session_affinity === 0 ? 'selected' : ''}>关闭</option>
              </select>
              <p class="fld-hint">按会话标识（X-Session-Id，或 system + 首条 user 的内容指纹）把同一段对话<b>钉死在同一账号</b>上：
                首次请求随机挑一把密钥，之后该对话只用它。它暂时不可用（限流/占用/额度）时本对话宁可返回 429
                让客户端重试，也<b>不会</b>换到别的账号——换账号正是上游风控要识别的特征。
                该密钥被停用/删除时才会重新挑一把。主源失败时也不会切备源换账号。</p>
            </div>
            <div class="fld">
              <label>密钥独占 <span class="fld-tip">忙的账号先不用</span></label>
              <select name="key_exclusive">
                <option value="-1" ${!src || +(src.key_exclusive ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                <option value="1" ${src && +src.key_exclusive === 1 ? 'selected' : ''}>开启</option>
                <option value="0" ${src && +src.key_exclusive === 0 ? 'selected' : ''}>关闭</option>
              </select>
              <p class="fld-hint">某账号正在处理请求时，其它请求直接越过它改用别的账号。
                目的是不把单个账号的每日额度瞬间打满（每日限额渠道建议打开）。</p>
            </div>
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

  /**
   * 账号凭据行（反代：含账号身份 / 积分 / 查积分 / 设备身份 / 最近签到）
   *
   * 三个按钮必须**每个反代协议都有**（需求第 9 条）：
   *   查积分    用本行凭据查余额（不消耗额度）
   *   设备身份  二级弹窗查看/随机 Machine-ID 与 Session-ID（可单条随机或一键随机）
   *   最近签到  展示最近一次签到时间（今天几点 / 昨天 / 具体日期）
   *
   * 为什么都放在账号行内：这些信息都是「按账号」的，放在渠道级会张冠李戴
   * （一个渠道常有多账号，各自积分/签到/设备身份互不相同）。
   */
  function accountRowHtml(k, i) {
    const v = s => (s === undefined || s === null) ? '' : s;
    const ck = k.checkin || {};
    const hl = k.health || {};
    return `
      <div class="skey-row" data-idx="${i}" data-account-key="${App.esc(v(k.account_key))}"
           data-checkin-at="${App.esc(ck.last_at || '')}" data-checkin-state="${App.esc(ck.state || '')}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="凭据 JSON（登录/上传后自动填入，保存时加密）"
               value="${App.esc(v(k.key_value))}">
        <span class="skey-meta" style="display:none;">
          <span class="skey-acc" data-acc data-fallback="${App.esc(v(k.account))}"></span>
          <!-- 健康度徽标：直接展示该账号此刻能不能用、为什么不能用。
               后端 keyHealthOf 已算好 level/label/seconds，前端只负责渲染，
               避免前后端判定口径漂移（显示「可用」实际却被跳过）。 -->
          ${healthBadge(k)}
          <span class="skey-credit" data-credit data-credit-json="${App.esc(k.credits ? JSON.stringify(k.credits) : '')}"></span>
          <button type="button" class="btn sm ghost skey-credit-btn" data-credit-btn
                  title="用本行凭据查询该账号的剩余积分（不消耗额度）">查积分</button>
          <button type="button" class="btn sm ghost skey-device-btn" data-device-btn
                  title="查看/随机该账号的设备身份（Machine-ID / Session-ID）">设备身份</button>
          <span class="skey-checkin" data-checkin title="最近一次签到时间"></span>
          <span class="skey-credit-detail" data-credit-detail style="display:none;"></span>
        </span>
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`;
  }

  /**
   * 健康度徽标。
   *
   * 只展示「需要管理员注意」的状态，可用的账号也显示一个弱化的「可用」，
   * 这样列表里每行状态一致、不会因为有的行有徽标有的没有而显得错位。
   *
   * 剩余时间格式：额度耗尽按「x小时/x天」（量级大），限流冷却按「Ns」。
   */
  function healthBadge(k) {
    const h = k.health || {};
    const level = h.level || 'ok';
    const label = h.label || '可用';
    const sec = +h.seconds || 0;
    let suffix = '';
    if (sec > 0) {
      suffix = sec >= 3600
        ? ' · ' + Math.floor(sec / 3600) + 'h' + (Math.floor(sec % 3600 / 60) || '') + 'm'
        : ' · ' + sec + 's';
    }
    const titles = {
      ok: '当前可用，参与转发',
      cooling: '撞到限流（分钟级限速），冷却结束后自动恢复',
      quota: '今日额度已耗尽（或日级限流），等到刷新时刻才恢复',
      busy: '另一请求正在使用该账号（密钥独占租约持有中）',
      degraded: '连续失败已达上限，被自动降级跳过；恢复成功一次即解除',
      off: '已停用，不参与转发',
    };
    return `<span class="skey-health" data-health="${App.esc(level)}"
                  title="${App.esc(titles[level] || '')}">${App.esc(label + suffix)}</span>`;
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

    // ---- 账号身份 / 积分 / 设备身份 / 最近签到 ----
    //
    // 统一在这里把 call 注入进去（2026-11-23 修复「查积分点了没反应」）：
    // 之前 SourceAccountInfo.mount 只传了协议与源 id，「查积分」按钮的
    // 事件委托（bindCreditButtons）全项目没人调用，按钮就是个死控件。
    const adminCall = (route, body) =>
      Api.call(apiBase + '?route=' + route, { method: 'POST', body, csrf: true });
    if (typeof SourceAccountInfo !== 'undefined') {
      document.querySelectorAll('.skey-row').forEach(el => SourceAccountInfo.bindRow(el));
      SourceAccountInfo.mount(
        src?.protocol || '',
        src ? src.id : 0,
        adminCall,
        SourceAccountInfo.defaultCreditRoute(src?.protocol || '')
      );
    }
    if (typeof SourceAccountDevice !== 'undefined') {
      SourceAccountDevice.mount({
        call: adminCall,
        sourceId: src ? src.id : 0,
        protocol: src?.protocol || '',
      });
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
          // 额度耗尽三项（2026-11-24 补齐）：与普通 API 源弹窗保持一致。
          // 缺这三项时后端「缺失就跳过」，反代渠道的额度配置永远存不进去。
          quota_exhausted_codes: (fld('quota_exhausted_codes')?.value || '').trim(),
          quota_reset_keywords: (fld('quota_reset_keywords')?.value || '').trim(),
          quota_reset_hour: (() => {
            const el = fld('quota_reset_hour');
            const n = el ? parseInt(String(el.value).trim(), 10) : 0;
            return Number.isFinite(n) && n >= 0 && n <= 23 ? n : 0;
          })(),
          // thinking_mode 不再由反代弹窗设置（2026-11-23 第 11 条）：
          // 现有自动逻辑（thinking_intent.go 的语义翻译 + thinking_probe.go 的
          // 保存时自动探测）会接管它——第一次请求完全按探测结果渲染，
          // 探测到结论后缓存 24h 复用。再放一个手填下拉只会与自动结论打架。
          // 但**既有值必须原样回传**：老源可能已经手工设过，清掉会改变行为。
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
          // 第14条：三态开关（-1 跟随全局 / 0 关 / 1 开）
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
