/* ============================================================
   API聚合网站 · API源编辑弹窗（视图层）
   职责：只产出弹窗的 HTML 字符串；事件绑定与提交逻辑在 source-modal.js。
   两种版式：
     - 通用（普通源）：分区（基本信息 / 连接配置 / 上游密钥 / 支持模型 / 高级选项）
       + 可选的「普通接口 / 反代接口」Tab；
     - relayOnly（admin/relay.html 专用）：没有 Tab，也没有普通源的连接/密钥/高级字段，
       只保留「渠道信息 / 认证方式 / 账号凭据 / 支持模型」，避免反代页面出现普通接口入口。
    2026-11-11 改版：高级选项新增「thinking 参数」开关（0自动/1总是/2从不），
       用于处置严格校验 thinking 的上游（如 AMD 会 400 unsupported_parameter）；
       反代专用版式把它放成隐藏字段，保存时不会把开关重置。
    2026-11-11 改版：把「一键签到（全部账号）」从『账号凭据』区块内部移到该区块**上方**，
       与「认证方式」并列成一条操作栏——签到是渠道级动作，不该埋在凭据列表里；
       每个账号的积分仍显示在各自凭据行下方（见 source-modal-account-info-*.js）。
   约束：字段 name、元素 id、.skey-row 结构与旧版完全一致，逻辑层无需改动。
   依赖：common.js（App.esc）
   ============================================================ */
'use strict';

window.SourceModalView = (() => {
  const v = s => (s === undefined || s === null) ? '' : s;

  /** 分区标题：序号 + 标题 + 说明 */
  const sec = (n, title, desc, body, cls = '') => `
    <section class="fsec ${cls}">
      <div class="fsec-h">
        <span class="fsec-n">${n}</span>
        <div class="fsec-t"><b>${title}</b>${desc ? `<span>${desc}</span>` : ''}</div>
      </div>
      ${body}
    </section>`;

  /** 支持模型区（普通源与反代源共用同一份 DOM 与 id，逻辑层不区分） */
  const modelsSec = (isEdit, isAdmin) => sec(4, '支持模型', '勾选 = 启用该模型，勾选「图片」= 多模态', `
    <div class="mtool">
      <input type="text" id="models-input" placeholder="输入关键词过滤下方列表，或输入模型名（逗号分隔）后回车添加">
      <button type="button" class="btn ghost sm" id="models-add">添加</button>
      <button type="button" class="btn ghost sm" id="models-fetch">获取模型列表（含倍率）</button>
      <button type="button" class="btn ghost sm" id="relay-probe-inline" style="display:none;">实测思考档位</button>
      <button type="button" class="btn ghost sm" id="models-speed">一键测速</button>
    </div>
    ${isEdit ? '' : '<p class="fld-hint">为安全起见，需先保存该源，再重新打开编辑弹窗，才能从 API 获取模型列表。</p>'}
    <div id="models-tip" class="hint" style="display:none;"></div>
    <div id="relay-effort-tip" class="relay-tip" style="display:none;"></div>
    <div class="models-box" id="models-box"></div>`);

  /** 模型分类下拉（0 免费 / 1 中等 / 2 高级 / 3 付费） */
  const tierField = src => `
    <div class="fld"><label>模型分类 <span class="fld-tip">决定哪个档位的密钥可调用</span></label>
      <select name="tier">
        <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>免费模型（免费密钥可调）</option>
        <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中等模型（中等密钥可调）</option>
        <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级模型（高级密钥可调）</option>
        <option value="3" ${src && +src.tier === 3 ? 'selected' : ''}>付费模型（仅付费密钥可调）</option>
      </select>
    </div>`;

  /** 反代专用版式：无 Tab，只列反代需要的字段（隐藏字段保证提交逻辑不变） */
  function relayOnly(p) {
    const { src, isEdit, rowHtml } = p;
    return `
      <div class="modal modal-src">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑反代渠道' : '新增反代渠道'}</h3>
        <div class="modal-sub">反代渠道借用官方客户端的登录态转发，只对本渠道的反代密钥开放；凭据加密入库、永不回显。</div>
        <form id="src-form">
        <div id="pane-normal" style="display:none">
          <input type="hidden" name="base_url" value="${App.esc(v(src?.base_url))}">
          <input type="hidden" name="balance_url" value="${App.esc(v(src?.balance_url))}">
          <input type="hidden" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}">
          <input type="hidden" name="context_budget_chars" value="${App.esc(v(src?.context_budget_chars) === '' ? 18000 : v(src?.context_budget_chars))}">
          <input type="hidden" name="thinking_mode" value="${v(src?.thinking_mode ?? 0)}">
          <input type="hidden" name="model_map" value="${App.esc(v(src?.model_map))}">
          <input type="hidden" name="extra_headers" value="${App.esc(v(src?.extra_headers))}">
          <input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''} style="display:none">
          <select name="protocol" style="display:none"></select>
        </div>

        ${sec(1, '渠道信息', '用于在列表中识别这个渠道', `
        <div class="fgrid">
          <div class="fld"><label>名称</label><input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder="如：Trae 主账号" required></div>
          <div class="fld"><label>优先级 <span class="fld-tip">数字越小越先用</span></label><input type="number" name="priority" value="${v(src?.priority) || 100}"></div>
          ${tierField(src)}
          <label class="fcheck"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该渠道</label>
        </div>`)}

        ${sec(2, '认证方式', '选渠道类型后按提示上传/登录，凭据自动填入下方', `
        <div id="pane-relay"></div>`)}

        <div id="relay-ck-bar" style="display:none;flex-wrap:wrap;gap:8px;align-items:center;margin:10px 0 4px;padding:8px 10px;border:1px solid var(--line-soft);border-radius:9px;background:var(--bg-2);">
          <span class="hint" style="margin:0;font-weight:600;">账号操作</span>
          <button type="button" class="btn sm ghost" id="relay-credits-all" style="display:none;">一键查积分（全部账号）</button>
          <button type="button" class="btn sm primary" id="relay-checkin-all" style="display:none;">一键签到（全部账号）</button>
          <span class="hint" id="relay-checkin-all-tip" style="margin:0;display:none;"></span>
        </div>

        ${sec(3, '账号凭据', '可保存多个账号，每行一个账号；凭据框下方标出该账号身份与积分，请求自动在账号间轮换', `
        <p class="hint" id="skey-acc-summary" style="display:none;"></p>
        <details>
          <summary class="hint" style="cursor:pointer;">查看 / 管理已保存的账号凭据（${(src?.keys || []).length || 1}）</summary>
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost sm" id="skey-add">＋ 添加账号</button>
        </details>`)}

        ${modelsSec(isEdit, true)}
        </form>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="submit" form="src-form" class="btn primary">保存</button>
        </div>
      </div>`;
  }

  /** 生成弹窗主体 HTML；参数全部由调用方预计算好 */
  function build(p) {
    const { src, isEdit, isAdmin, hideRelay, relayOnly: only, rowHtml } = p;
    if (isAdmin && only) return relayOnly(p);
    const keyHint = isAdmin
      ? '一个源可配多个上游密钥，请求按顺序使用：第一个启用密钥优先，失败自动切换下一个。'
      : '上游为 OpenAI 兼容接口；自有源对本人不限密钥档位，路由时优先于后台全局源。一个源可配多个密钥，顺序主备自动切换。';

    return `    
      <div class="modal modal-src">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑 API 源' : (isAdmin ? '新增 API 源' : '接入自己的API')}</h3>
        <div class="modal-sub">${keyHint}</div>
        ${isAdmin && !hideRelay ? `<div class="src-tabs" role="tablist">
          <button type="button" class="src-tab active" data-pane="normal" role="tab">普通接口</button>
          <button type="button" class="src-tab" data-pane="relay" role="tab">反代接口</button>
        </div>` : ''}
        <form id="src-form">
        <div id="pane-normal">

          ${sec(1, '基本信息', '用于在列表中识别这个源', `
          <div class="fgrid">
            <div class="fld"><label>名称</label><input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder="如：日日新 / DeepSeek 官方" required></div>
            <div class="fld"><label>优先级 <span class="fld-tip">数字越小越先用</span></label><input type="number" name="priority" value="${v(src?.priority) || 100}"></div>
            ${isAdmin ? tierField(src) : ''}
            <div class="fld"><label>上游协议</label>
              <select name="protocol">
                <option value="openai" ${!src || (src.protocol || 'openai') === 'openai' ? 'selected' : ''}>OpenAI 兼容（/chat/completions）</option>
                <option value="anthropic" ${src?.protocol === 'anthropic' ? 'selected' : ''}>Anthropic Messages（/v1/messages）</option>
                ${isAdmin ? `<option value="workbuddy" ${src?.protocol === 'workbuddy' ? 'selected' : ''}>WorkBuddy（CodeBuddy 身份头 + 自动续期）</option>` : ''}
              </select>
            </div>
            <label class="fcheck"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该源</label>
          </div>`)}

          ${sec(2, '连接配置', '上游地址与网络选项', `
          <div class="fgrid">
            <div class="fld wide"><label>上游完整 URL <span class="fld-tip">必须含接口路径</span></label>
              <input type="text" name="base_url" value="${App.esc(v(src?.base_url))}" placeholder="https://api.deepseek.com/v1/chat/completions" required>
            </div>
            <div class="fld"><label>余额查询 URL <span class="fld-tip">${isAdmin ? '可选，DeepSeek 为 /user/balance' : '可选'}</span></label>
              <input type="text" name="balance_url" value="${App.esc(v(src?.balance_url))}" placeholder="https://api.deepseek.com/user/balance">
            </div>
            <div class="fld"><label>限流状态码 <span class="fld-tip">留空 = 仅 429</span></label>
              <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder="如 429,503（部分上游用 503/529 表示过载）">
              <p class="fld-hint">该源返回这些状态码时视为「限流」，流式请求会挂起重试。</p>
            </div>
            <label class="fcheck wide"><input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''}> 走代理 <span class="fld-hint" style="margin:0">该源国内无法直连时，经全局代理转发</span></label>
          </div>`)}

          ${sec(3, '上游密钥', '可配多个，按顺序主备自动切换', `
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost sm" id="skey-add">＋ 添加密钥</button>`)}

          ${modelsSec(isEdit, isAdmin)}

          ${sec(5, '高级选项', '不填保持默认', `
          <div class="fgrid">
            <div class="fld"><label>模型映射 <span class="fld-tip">JSON 对象，可选</span></label>
              <textarea name="model_map" placeholder='${isAdmin ? '{"glm-4":"glm-4.7-flash"}' : '{"deepseek":"deepseek-v4-pro"}'}'>${App.esc(v(src?.model_map))}</textarea>
            </div>
            <div class="fld"><label>附加请求头 <span class="fld-tip">JSON 对象，可选</span></label>
              <textarea name="extra_headers" placeholder='{"X-Api-Key":"sk-xxx"}'>${App.esc(v(src?.extra_headers))}</textarea>
            </div>
            <div class="fld"><label>thinking 参数 <span class="fld-tip">该上游是否接受 thinking 字段</span></label>
              <select name="thinking_mode">
                <option value="0" ${!src || +(src.thinking_mode || 0) === 0 ? 'selected' : ''}>自动（模型名 deepseek 开头才发）</option>
                <option value="1" ${src && +(src.thinking_mode || 0) === 1 ? 'selected' : ''}>总是发送 thinking</option>
                <option value="2" ${src && +(src.thinking_mode || 0) === 2 ? 'selected' : ''}>从不发送（严格校验的上游选这个）</option>
              </select>
              <p class="fld-hint">自动＝沿用 DeepSeek 优化规则。AMD 这类 OpenAI 兼容网关不认识 thinking，会直接 400，选「从不」即改用客户端自带的 reasoning_effort。</p>
            </div>
            <div class="fld"><label>上下文预算 <span class="fld-tip">字符数，0 = 不裁剪</span></label>
              <input type="number" name="context_budget_chars" min="0" max="2000000" step="1000" value="${App.esc(v(src?.context_budget_chars) === '' ? 18000 : v(src?.context_budget_chars))}" placeholder="18000">
              <p class="fld-hint">发往上游前把消息裁到该字符数以内，超出部分按轮丢弃（仅 Trae 类反代使用）。Trae 实测约 2.3 万字符可过、2.5 万起报 4026，建议 18000。</p>
            </div>
          </div>`)}

        </div><!-- /pane-normal -->
        ${isAdmin ? '<div id="pane-relay" style="display:none;"></div>' : ''}
        </form>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="submit" form="src-form" class="btn primary">保存</button>
        </div>
      </div>`;
  }

  return { build };
})();
