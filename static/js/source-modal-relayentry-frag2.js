/* ============================================================
   反代渠道编辑弹窗 · 表单 HTML 片段（第 2 部分）
   ------------------------------------------------------------
   从 source-modal-relayentry.js 拆出（原文件 469 行，超 200 行硬上限）。
   本文件：第 3 节「账号凭据」+ 第 4 节「支持模型」。

   这两节共用「账号行」与「模型勾选」的 DOM 契约：
     #skey-list / #skey-add    账号行容器与添加按钮
     #models-box / #models-input  模型勾选与筛选
   事件绑定不在本文件（在 source-modal-relay-*.js 与迁移/模型子模块里）。
   ============================================================ */
'use strict';

const SourceModalRelayEntryFrag2 = (() => {

  /**
   * 表单第 3-4 节
   * @param {object} ctx { src, rowHtml, isEdit, sec }
   * @returns {string} HTML
   */
  function html(ctx) {
    const { src, rowHtml, isEdit, sec } = ctx;
    return `
          ${sec(3, '账号凭据', '可保存多个账号，每行一个；请求自动在账号间轮换。查看时脱敏，编辑弹窗显示原文，保存时按原文加密入库', `
          <!-- 额度包显示开关（渠道级查看偏好，见 source-modal-credit-pkg.js）
               放在「账号凭据」标题下：它控制的正是下方每个账号行里的额度包明细。 -->
          ${typeof SourceModalCreditPkg !== 'undefined' ? SourceModalCreditPkg.html(src) : ''}
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost sm" id="skey-add">＋ 添加账号</button>
          <button type="button" class="btn ghost sm" id="relay-account-export">导出账号</button>
          <button type="button" class="btn ghost sm" id="relay-account-import">导入账号</button>
          <input type="file" id="relay-account-file" accept=".json,application/json" style="display:none;">`)}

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
    `;
  }

  return { html };
})();
