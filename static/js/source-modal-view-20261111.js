/* ============================================================
   API聚合网站 · API源编辑弹窗（视图层）
   职责：只产出弹窗的 HTML 字符串；事件绑定与提交逻辑在 source-modal-20261109.js。
   版式：分区（基本信息 / 连接配置 / 上游密钥 / 支持模型 / 高级选项），
        字段两栏网格，页脚由 App.modal 提到固定区（保存按钮用 form 属性关联表单）。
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

  /** 生成弹窗主体 HTML；参数全部由调用方预计算好 */
  function build(p) {
    const { src, isEdit, isAdmin, hideRelay, rowHtml } = p;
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
            ${isAdmin ? `
            <div class="fld"><label>模型分类 <span class="fld-tip">决定哪个档位的密钥可调用</span></label>
              <select name="tier">
                <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>免费模型（免费密钥可调）</option>
                <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中等模型（中等密钥可调）</option>
                <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级模型（高级密钥可调）</option>
                <option value="3" ${src && +src.tier === 3 ? 'selected' : ''}>付费模型（仅付费密钥可调）</option>
              </select>
            </div>` : ''}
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

          ${sec(4, '支持模型', '勾选 = 启用该模型，勾选「图片」= 多模态', `
          <div class="mtool">
            <input type="text" id="models-input" placeholder="输入关键词过滤下方列表，或输入模型名（逗号分隔）后回车添加">
            <button type="button" class="btn ghost sm" id="models-add">添加</button>
            <button type="button" class="btn ghost sm" id="models-fetch">从 API 获取</button>
            <button type="button" class="btn ghost sm" id="models-speed">一键测速</button>
          </div>
          ${isEdit ? '' : '<p class="fld-hint">为安全起见，需先保存该源，再重新打开编辑弹窗，才能从 API 获取模型列表。</p>'}
          <div id="models-tip" class="hint" style="display:none;"></div>
          <div class="models-box" id="models-box"></div>`)}

          ${sec(5, '高级选项', '不填保持默认', `
          <div class="fgrid">
            <div class="fld"><label>模型映射 <span class="fld-tip">JSON 对象，可选</span></label>
              <textarea name="model_map" placeholder='${isAdmin ? '{"glm-4":"glm-4.7-flash"}' : '{"deepseek":"deepseek-v4-pro"}'}'>${App.esc(v(src?.model_map))}</textarea>
            </div>
            <div class="fld"><label>附加请求头 <span class="fld-tip">JSON 对象，可选</span></label>
              <textarea name="extra_headers" placeholder='{"X-Api-Key":"sk-xxx"}'>${App.esc(v(src?.extra_headers))}</textarea>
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
