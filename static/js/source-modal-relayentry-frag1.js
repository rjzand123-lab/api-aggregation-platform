/* ============================================================
   反代渠道编辑弹窗 · 表单 HTML 片段构建
   ------------------------------------------------------------
   从 source-modal-relayentry.js 拆出（原文件 469 行，超 200 行硬上限）。
   拆法：按「表单分节」切成 3 个片段文件，本文件是第 1 部分
   （渠道信息 / 认证方式 / 账号操作条）。

   为什么按分节拆：这几节是表单上并列的视觉区块，彼此没有共享状态，
   改一节不必读另外几节。原来的 buildHtml 一个函数 137 行，
   AI 要改「认证方式」得先读完整个高级选项区块，容易改错位置。

   2026-12-15 提示精简：本节 2 条长提示文案收短，
   原理性内容（档位沿革）收进 ⓘ，与 frag3 同一套分寸。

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
              <input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder="如：Trae 主账号" required>
            </div>
            <div class="fld"><label>优先级 <span class="fld-tip">数字越小越先用</span></label>
              <input type="number" name="priority" value="${v(src?.priority) || 100}" placeholder="100">
            </div>
            <div class="fld"><label>模型分类 <span class="fld-tip">决定哪个档位的密钥可调用</span></label>
              <select name="tier">
                <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>初级模型（初级密钥可调）</option>
                <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中级模型（中级密钥可调）</option>
                <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级模型（高级密钥可调）</option>
                <option value="3" ${!src || +src.tier >= 3 ? 'selected' : ''}>最高模型（最高级密钥可调）</option>
              </select>
              <details class="fld-note"><summary>通常选「最高」</summary><div>2026-12-03 起反代渠道不再是独立档位，就是普通源，按档位选即可。存量 tier=4 的源已自动并入最高档。</div></details>
            </div>
            <div class="fld"><label class="fcheck wide"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该渠道</label></div>
          </div>`)}

          ${sec(2, '认证方式', '选协议后按提示登录或上传，凭据自动填入下方', `
          <div id="pane-relay"></div>`)}

          ${(typeof window !== 'undefined' && window.__relayUserSide) ? '' : `<div id="relay-ck-bar" class="relay-ck-bar" style="display:none;">
            <span class="relay-ck-bar-h">批量操作</span>
            <button type="button" class="btn sm ghost" id="relay-credits-all" style="display:none;">查积分（全部账号）</button>
            <button type="button" class="btn sm primary" id="relay-checkin-all" style="display:none;">签到（全部账号）</button>
            <span class="hint" id="relay-checkin-all-tip" style="margin:0;display:none;"></span>
          </div>`}
    `;
  }

  return { html };
})();
