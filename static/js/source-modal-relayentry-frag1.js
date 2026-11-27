/* ============================================================
   反代渠道编辑弹窗 · 表单 HTML 片段构建
   ------------------------------------------------------------
   从 source-modal-relayentry.js 拆出（原文件 469 行，超 200 行硬上限）。
   拆法：按「表单分节」切成 3 个片段文件，本文件是第 1 部分
   （渠道信息 / 认证方式 / 账号操作条）。

   为什么按分节拆：这几节是表单上并列的视觉区块，彼此没有共享状态，
   改一节不必读另外几节。原来的 buildHtml 一个函数 137 行，
   AI 要改「认证方式」得先读完整个高级选项区块，容易改错位置。

   用法：由 source-modal-relayentry.js 的 buildHtml 按顺序拼接。
   ============================================================ */
'use strict';

const SourceModalRelayEntryFrag1 = (() => {

  /**
   * 表单第 1-2 节 + 账号操作条
   * @param {object} ctx { src, isEdit, sec }
   * @returns {string} HTML
   */
  function html(ctx) {
    const { src, sec } = ctx;
    const v = s => (s === undefined || s === null) ? '' : s;
    return `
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
                <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>初级模型（初级密钥可调）</option>
                <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中级模型（中级密钥可调）</option>
                <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级模型（高级密钥可调）</option>
                <option value="3" ${src && +src.tier === 3 ? 'selected' : ''}>最高模型（最高级密钥可调）</option>
                <option value="4" ${src && +src.tier === 4 ? 'selected' : ''}>最高（反代渠道，仅最高级密钥可调）</option>
              </select>
              <p class="fld-hint">反代渠道通常选「最高（反代渠道）」：tier=4 只对反代/全权限/超级密钥开放。
                改成 0~3 会让该渠道对相应档位的普通密钥也开放，请确认后再改。</p>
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
    `;
  }

  return { html };
})();
