/* ============================================================
   反代弹窗 · Trae 面板的主体标记（上传入口 + 操作区按钮）
   从 source-modal-relay-trae*.js 拆出：标记改动频繁，和上报/解析逻辑分开维护。
   关联：source-modal-relay-trae.js（拼接与事件绑定）
   ============================================================ */
'use strict';

const RelayTraeView = (() => {
  /** 顶部：通道开关 + 扫码登录 + 路径说明 + 两个上传入口 + 粘贴解析 + 状态 */
  const topHtml = (src) => `
    <div class="row" style="margin-top:8px;">
      <div class="fld">
        <label class="fcheck wide">
          <input type="checkbox" name="trae_legacy" ${src && +src.trae_legacy === 1 ? 'checked' : ''}>
          使用旧通道（大概率存在无法使用情况）
        </label>
        <p class="fld-hint">默认走新通道 create_agent_task；勾选后改用旧通道 llm_utils_chat，可能被上游限流 4011。</p>
      </div>
    </div>
    <div class="row" style="margin-top:8px;">
      <div><button type="button" class="btn primary" id="relay-trae-login" style="width:100%;">
        扫码登录 Trae（推荐，token 过期后不用再导文件）</button></div>
    </div>
    <p class="hint" style="margin:6px 0 0;font-size:var(--fs-1, 11px);">
      点上方按钮打开授权页，完成登录后把浏览器地址栏的地址粘回弹窗即可；
      设备身份由本站生成并保存，可长期自动续期。</p>

    <div class="row" style="margin-top:14px;">
      <div><label>① storage.json（凭据）</label>
        <input type="file" id="relay-trae-file" accept=".json,.txt,application/json,text/plain" style="width:100%;"></div>
    </div>
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn primary" id="relay-trae-parse" style="width:100%;">上传并解析凭据</button></div>
    </div>
    <label style="margin-top:10px;">或粘贴凭据内容（storage.json / credential.json / dGMF 密文）</label>
    <textarea id="relay-trae-raw" rows="3" autocomplete="off" spellcheck="false"
      placeholder='粘贴文件内容，例如 {"token":"eyJ...","deviceId":"...","appId":"..."}'></textarea>
    <div class="row" style="margin-top:6px;">
      <div><button type="button" class="btn ghost" id="relay-trae-paste" style="width:100%;">解析粘贴内容</button></div>
    </div>
    <div class="row" style="margin-top:14px;">
      <div><label>② state.vscdb（模型+档位）或 models.json</label>
        <input type="file" id="relay-trae-models-file" accept=".vscdb,.json,application/json,application/octet-stream" style="width:100%;"></div>
    </div>
    <div class="row" style="margin-top:8px;">
      <div><button type="button" class="btn primary" id="relay-trae-models-import" style="width:100%;">上传并导入模型列表（含档位）</button></div>
    </div>
    <p class="hint mono" id="relay-trae-tip" style="display:none;word-break:break-all;white-space:pre-wrap;line-height:1.6;"></p>`;

  /** 操作区：积分 / 模型列表（含倍率）/ 倍率明细
   *  签到已移到「账号凭据」区顶部，一次给该渠道全部账号签到（见 source-modal-account-bulk*.js） */
  const opsHtml = () => `
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-trae-credits" style="width:100%;">查询积分</button></div>
    </div>
    <p class="hint" id="relay-trae-bill-tip" style="display:none;"></p>
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-trae-models" style="width:100%;">获取模型列表（含倍率）</button></div>
      <div><button type="button" class="btn ghost" id="relay-trae-rates" style="width:100%;">查看倍率表</button></div>
    </div>
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-trae-draw" style="width:100%;">文生图（按张扣积分）</button></div>
    </div>`;

  return { topHtml, opsHtml };
})();
