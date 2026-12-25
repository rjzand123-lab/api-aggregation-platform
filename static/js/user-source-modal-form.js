/* ============================================================
   用户端 · API源编辑弹窗 · 表单模板
   职责：生成弹窗静态 HTML（与拆分前逐字节一致，值转义沿用 App.esc）。
   关联：user-source-modal-20261110.js 中 App.modal(UserSourceModalForm.html(...)) 调用。
   ============================================================ */
(function () {
  'use strict';

  // 与原实现一致的空值归一化（避免 null/undefined 直接进 value）
  function v(s) { return (s === undefined || s === null) ? '' : s; }

  /** 旧版反代协议下拉选项（现已停用：用户端改走两级选择与渠道面板，保留函数避免加载期引用报错） */
  function relayOpts(src) {
    const ctx = window.UserSourceRelayCtx;
    if (!ctx || !ctx.canCreate) return '';
    // 编辑既有反代源时，即使权限被回收也要能显示当前值，否则下拉会跳回 openai
    const cur = src && src.protocol ? String(src.protocol) : '';
    // 只渲染**该用户被授权**的渠道（后端 me 返回 relay_protocols 数组）。
    // 不渲染未授权项，避免用户选了一个提交后才被 403 的假选项。
    const allowed = Array.isArray(ctx.protocols) ? ctx.protocols : [];
    // 2026-12-11：只保留四套在营渠道。kiro / qwen-code / iflow / gemini-cli
    // 已从后端 RelayProtocolList 移除，这里同步删掉，避免出现「选了提交后被拒」的假选项。
    const names = {
      workbuddy: 'WorkBuddy（腾讯 CodeBuddy 通道）',
      trae: 'Trae（字节 Trae CN）',
      qoder: 'Qoder（阿里 Qoder CN）',
      doubao: '豆包（Doubao 网页版）',
    };
    return allowed.filter(p => names[p]).map(p =>
      '<option value="' + p + '"' + (cur === p ? ' selected' : '') + '>' + App.esc(names[p]) + '</option>'
    ).join('');
  }

  function html(src, isEdit, rowHtml, protocol) {
    const sec = (n, title, desc, body) => `
      <section class="fsec">
        <div class="fsec-h">
          <span class="fsec-n">${n}</span>
          <div class="fsec-t"><b>${title}</b>${desc ? `<span>${desc}</span>` : ''}</div>
        </div>
        ${body}
      </section>`;
    return `
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑 API 源' : '接入自己的API'}</h3>
        <div class="modal-sub">上游协议在下方选择（OpenAI 兼容 / Anthropic Messages），网关按所选协议收发；自有源对本人不限密钥档位，路由时优先于后台全局源。一个源可配多个密钥，顺序主备自动切换。</div>
        <form id="src-form">
          <!-- 浮动标签（.ff）：input 在前、label 紧随其后，placeholder 必须是一个空格。
               原 placeholder 里的说明文字搬到字段下方的 .ff-hint，
               因为 placeholder 一输入就消失，而这类说明恰恰是输入时要看的。 -->
          ${sec(1, '基本信息', '用于在列表中识别这个源', `
          <div class="row">
            <div class="ff">
              <input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder=" " required>
              <label>名称</label>
            </div>
            <div class="ff">
              <input type="number" name="priority" value="${v(src?.priority) || 100}" placeholder=" ">
              <label>优先级（越小越先用）</label>
            </div>
          </div>`)}

          ${sec(2, '连接配置', '上游地址与协议', `
          <div class="ff">
            <input type="text" name="base_url" value="${App.esc(v(src?.base_url))}" placeholder=" " required>
            <label>上游完整URL（含路径）</label>
          </div>
          <p class="ff-hint">例：https://api.deepseek.com/v1 —— 末尾接口路径可省略，保存时自动补全；重复的路径会自动去重</p>
          <div class="ff">
            <select name="protocol">
              <option value="openai" ${((protocol || src?.protocol || 'openai') === 'openai' && !((src?.base_url || '').includes('maas-api.antdigital.com'))) ? 'selected' : ''}>OpenAI 兼容（/chat/completions）</option>
              <option value="anthropic" ${(protocol || src?.protocol) === 'anthropic' ? 'selected' : ''}>Anthropic Messages（/v1/messages）</option>
              <option value="alipay" ${((protocol || src?.protocol) === 'alipay' || ((protocol || src?.protocol) === 'openai' && (src?.base_url || '').includes('maas-api.antdigital.com'))) ? 'selected' : ''}>支付宝 MaaS（/v1/chat/completions，支持指定厂商）</option>
            </select>
            <label>上游协议</label>
          </div>
          <div class="ff">
            <input type="text" name="balance_url" value="${App.esc(v(src?.balance_url))}" placeholder=" ">
            <label>余额查询URL（可选）</label>
          </div>
          <p class="ff-hint">例：https://api.deepseek.com/user/balance</p>`)}

          ${sec(3, '上游密钥', '可配多个，按顺序主备自动切换；查看时脱敏，编辑弹窗显示原文，保存时按原文加密入库', `
          <label>上游密钥（多密钥顺序主备；此处编辑显示原文，保存时加密入库）</label>
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost" id="skey-add">＋ 添加密钥</button>`)}

          ${sec(4, '支持模型', '勾选 = 启用该模型', `
          <label>支持模型（从 API 获取或手动输入；勾选=启用该模型，勾选"图片"=多模态）</label>
          <div class="skey-row">
            <input type="text" id="models-input" placeholder="输入关键词过滤模型列表；或输入模型名，逗号分隔，回车/点添加">
            <button type="button" class="btn ghost" id="models-add">添加</button>
            <button type="button" class="btn ghost" id="models-fetch">从 API 获取</button>
            <button type="button" class="btn ghost" id="models-speed">一键测速</button>
          </div>
          ${isEdit ? '' : '<p class="hint">为安全起见，需先保存该源，再重新打开编辑弹窗，才能从 API 获取模型列表</p>'}
          <div id="models-tip" class="hint" style="display:none;"></div>
          <div class="models-box" id="models-box"></div>`)}

          ${sec(5, '高级选项', '不填保持默认', `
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
          <label style="margin-top:12px;"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该源</label>`)}
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`;
  }

  window.UserSourceModalForm = { html: html };
})();
