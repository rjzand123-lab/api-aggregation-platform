/* ============================================================
   用户端 · API源编辑弹窗 · 表单模板
   职责：生成弹窗静态 HTML（与拆分前逐字节一致，值转义沿用 App.esc）。
   关联：user-source-modal-20261110.js 中 App.modal(UserSourceModalForm.html(...)) 调用。
   ============================================================ */
(function () {
  'use strict';

  // 与原实现一致的空值归一化（避免 null/undefined 直接进 value）
  function v(s) { return (s === undefined || s === null) ? '' : s; }

  function html(src, isEdit, rowHtml) {
    return `
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑 API 源' : '接入自己的API'}</h3>
        <div class="modal-sub">上游协议在下方选择（OpenAI 兼容 / Anthropic Messages），网关按所选协议收发；自有源对本人不限密钥档位，路由时优先于后台全局源。一个源可配多个密钥，顺序主备自动切换。</div>
        <form id="src-form">
          <!-- 浮动标签（.ff）：input 在前、label 紧随其后，placeholder 必须是一个空格。
               原 placeholder 里的说明文字搬到字段下方的 .ff-hint，
               因为 placeholder 一输入就消失，而这类说明恰恰是输入时要看的。 -->
          <div class="row">
            <div class="ff">
              <input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder=" " required>
              <label>名称</label>
            </div>
            <div class="ff">
              <input type="number" name="priority" value="${v(src?.priority) || 100}" placeholder=" ">
              <label>优先级（越小越先用）</label>
            </div>
          </div>
          <div class="ff">
            <input type="text" name="base_url" value="${App.esc(v(src?.base_url))}" placeholder=" " required>
            <label>上游完整URL（含路径）</label>
          </div>
          <p class="ff-hint">例：https://api.deepseek.com/v1/chat/completions</p>
          <div class="ff">
            <select name="protocol">
              <option value="openai" ${!src || (src.protocol || 'openai') === 'openai' ? 'selected' : ''}>OpenAI 兼容（/chat/completions）</option>
              <option value="anthropic" ${src?.protocol === 'anthropic' ? 'selected' : ''}>Anthropic Messages（/v1/messages）</option>
            </select>
            <label>上游协议</label>
          </div>
          <label>上游密钥（多密钥顺序主备）</label>
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost" id="skey-add">＋ 添加密钥</button>
          <div class="ff">
            <input type="text" name="balance_url" value="${App.esc(v(src?.balance_url))}" placeholder=" ">
            <label>余额查询URL（可选）</label>
          </div>
          <p class="ff-hint">例：https://api.deepseek.com/user/balance</p>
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
          <div class="ff">
            <textarea name="model_map" placeholder=" ">${App.esc(v(src?.model_map))}</textarea>
            <label>模型映射（JSON对象，可选）</label>
          </div>
          <p class="ff-hint">例：{"deepseek":"deepseek-v4-pro"}</p>
          <div class="ff">
            <textarea name="extra_headers" placeholder=" ">${App.esc(v(src?.extra_headers))}</textarea>
            <label>附加请求头（JSON对象，可选）</label>
          </div>
          <p class="ff-hint">例：{"X-Api-Key":"sk-xxx"}</p>
          <div class="ff">
            <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder=" ">
            <label>限流状态码（可选，逗号分隔）</label>
          </div>
          <p class="ff-hint">留空 = 仅 429；部分服务商用 503/529 表示过载可填 429,503</p>
          <p class="hint">该源返回这些状态码时视为「限流」，流式请求会挂起重试（默认 429）。</p>
          <label style="margin-top:12px;"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该源</label>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`;
  }

  window.UserSourceModalForm = { html: html };
})();
