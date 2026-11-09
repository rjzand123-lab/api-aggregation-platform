/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · WorkBuddy 协议
   职责：WorkBuddy 渠道的面板主体——账号区域 + 扫码登录拿凭据，
         以及积分/签到/模型（含倍率）/实测思考档位四个操作按钮。
   控件与改造前完全一致，只是从协议路由层拆出来（原文件超 200 行）。
   依赖：RelayOps（source-modal-relay-ops*.js，操作逻辑）
   ============================================================ */
'use strict';

const RelayWb = (() => {
  /** 顶部：账号区域 + 登录按钮 + 授权链接框 */
  const topHtml = () => `
    <div class="row">
      <div>
        <label>账号区域</label>
        <select id="relay-region">
          <option value="global">国际版（workbuddy.ai）</option>
          <option value="cn">国区（copilot.tencent.com）</option>
        </select>
      </div>
      <div>
        <label>&nbsp;</label>
        <button type="button" class="btn primary" id="relay-login" style="width:100%;">登录获取凭据</button>
      </div>
    </div>
    <div id="relay-login-box" style="display:none;">
      <p class="hint" id="relay-login-tip"></p>
      <p><a id="relay-authurl" href="#" target="_blank" rel="noopener" class="mono" style="word-break:break-all;">点击打开授权链接 →</a></p>
      <p class="hint">在任意浏览器打开上面的链接，扫码或手机号登录；授权完成后本窗口会自动填入凭据。</p>
    </div>`;

  /** 操作区：积分 / 签到 / 模型列表 / 档位实测 */
  const opsHtml = () => `
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-credits" style="width:100%;">查询积分</button></div>
      <div><button type="button" class="btn ghost" id="relay-checkin" style="width:100%;">签到</button></div>
    </div>
    <p class="hint" id="relay-bill-tip" style="display:none;"></p>
    <div class="row" style="margin-top:10px;">
      <div><button type="button" class="btn ghost" id="relay-fetch-models" style="width:100%;">获取模型列表（含倍率）</button></div>
      <div><button type="button" class="btn ghost" id="relay-probe" style="width:100%;">实测思考档位</button></div>
    </div>
    <p class="hint" id="relay-probe-tip" style="display:none;"></p>`;

  /** 把操作区按钮接到 RelayOps（每次重绘后重新接，旧 DOM 已丢弃） */
  function bind(ops) {
    const on = (id, fn) => { const el = document.getElementById(id); if (el) el.addEventListener('click', fn); };
    on('relay-login', ops.login);
    on('relay-credits', ops.credits);
    on('relay-checkin', ops.checkin);
    on('relay-fetch-models', ops.fetchModels);
    on('relay-probe', ops.probe);
  }

  return { topHtml, opsHtml, bind };
})();
