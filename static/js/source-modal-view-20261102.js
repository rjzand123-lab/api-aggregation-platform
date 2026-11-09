/* ============================================================
   API聚合网站 · API源编辑弹窗（视图层）
   职责：只产出弹窗的 HTML 字符串；事件绑定与提交逻辑在 source-modal-20261109.js。
   从主文件拆出（原文件 206 行，超 200 行规范），拆后两侧各自都在 200 行内。
   依赖：common.js（App.esc）
   ============================================================ */
'use strict';

window.SourceModalView = (() => {
  const v = s => (s === undefined || s === null) ? '' : s;

  /** 生成弹窗主体 HTML；参数全部由调用方预计算好 */
  function build(p) {
    const { src, isEdit, isAdmin, hideRelay, rowHtml } = p;
    return `    
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑 API 源' : (isAdmin ? '新增 API 源' : '接入自己的API')}</h3>
        ${isAdmin && !hideRelay ? `<div class="src-tabs" role="tablist">
          <button type="button" class="src-tab active" data-pane="normal" role="tab">普通接口</button>
          <button type="button" class="src-tab" data-pane="relay" role="tab">反代接口</button>
        </div>` : ''}
        <div class="modal-sub">${isAdmin
          ? '一个源可配多个上游密钥，请求按顺序使用：第一个启用密钥优先，失败自动切换下一个。'
          : '上游为 OpenAI 兼容接口；自有源对本人不限密钥档位，路由时优先于后台全局源。一个源可配多个密钥，顺序主备自动切换。'}</div>
        <form id="src-form">
        <div id="pane-normal">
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
          <label>限流状态码（可选，逗号分隔）</label>
          <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder="留空 = 仅 429；部分上游用 503/529 表示过载可填 429,503">
          <p class="hint">该源返回这些状态码时视为「限流」，流式请求会挂起重试（默认 429）。</p>
          <label style="margin-top:12px;"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该源</label>
        </div><!-- /pane-normal -->
        ${isAdmin ? '<div id="pane-relay" style="display:none;"></div>' : ''}
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`;
  }

  return { build };
})();
