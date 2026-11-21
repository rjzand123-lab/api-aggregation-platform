/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · WorkBuddy 协议
   职责：WorkBuddy 渠道的面板主体——账号区域 + 扫码登录拿凭据，
         以及积分/模型（含倍率）/实测思考档位三个操作按钮；
         签到已移到「账号凭据」区顶部，一次给该渠道全部账号签到。
   控件与改造前完全一致，只是从协议路由层拆出来（原文件超 200 行）。
   依赖：RelayOps（source-modal-relay-ops*.js，操作逻辑）
   ============================================================ */
'use strict';

const RelayWb = (() => {
  /** 顶部：账号区域 + 登录按钮 + 授权链接框 */
  const topHtml = () => `
    <div class="fsec">
      <div class="fsec-h">
        <div class="fsec-t">
          <b>登录账号</b>
          <span>扫码或手机号授权后自动填入凭据，token 到期自动续期</span>
        </div>
      </div>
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
      <div id="relay-login-box" class="relay-callout" style="display:none;">
        <p class="hint" id="relay-login-tip"></p>
        <p><a id="relay-authurl" href="#" target="_blank" rel="noopener" class="mono" style="word-break:break-all;">点击打开授权链接 →</a></p>
        <p class="hint">在任意浏览器打开上面的链接，扫码或手机号登录；授权完成后本窗口会自动填入凭据。</p>
      </div>
    </div>`;

  /**
   * 操作区：积分 / 模型列表 / 档位实测。
   *
   * 布局改版要点（原版是四个按钮裸露堆叠，结果只有一行灰色小字）：
   *   1. 三个操作按「查额度 / 取目录 / 测档位」分成独立小节，各有标题与说明，
   *      不再让用户猜每个按钮干什么；
   *   2. 积分结果用卡片呈现（大数字 + 进度条 + 套餐明细），替代原来那行
   *      "剩余 xxx　套餐名：剩 x / 共 y" 拼接文本——字段缺失时那行会变成
   *      "1500100100" 这类无分隔乱码，卡片化后每个值有独立标签，缺值显示「—」；
   *   3. 提示区统一 .relay-tip 样式，成功/失败用色区分，不再是同一种灰。
   */
  const opsHtml = () => `
    <div class="fsec">
      <div class="fsec-h">
        <div class="fsec-t">
          <b>额度</b>
          <span>读取该账号的套餐余量（免费计划每月重置）</span>
        </div>
      </div>
      <button type="button" class="btn ghost" id="relay-credits" style="width:100%;">查询积分</button>
      <div id="relay-bill-tip" class="relay-tip" style="display:none;"></div>
      <div id="relay-credits-card" class="relay-credit-card" style="display:none;"></div>
    </div>
    <div class="fsec">
      <div class="fsec-h">
        <div class="fsec-t">
          <b>模型目录</b>
          <span>从上游拉取可用模型（含积分倍率，越低越便宜）</span>
        </div>
      </div>
      <button type="button" class="btn ghost" id="relay-fetch-models" style="width:100%;">获取模型列表（含倍率）</button>
      <div id="relay-probe-tip" class="relay-tip" style="display:none;"></div>
    </div>
    <div class="fsec">
      <div class="fsec-h">
        <div class="fsec-t">
          <b>思考档位实测</b>
          <span>对首个已启用模型发探测请求，确认其接受哪些 reasoning_effort 档位（消耗少量积分）</span>
        </div>
      </div>
      <button type="button" class="btn ghost" id="relay-probe" style="width:100%;">实测思考档位</button>
      <div id="relay-effort-tip" class="relay-tip" style="display:none;"></div>
    </div>`;

  /** 把操作区按钮接到 RelayOps（每次重绘后重新接，旧 DOM 已丢弃） */
  function bind(ops) {
    const on = (id, fn) => { const el = document.getElementById(id); if (el) el.addEventListener('click', fn); };
    on('relay-login', ops.login);
    on('relay-credits', ops.credits);
    on('relay-fetch-models', ops.fetchModels);
    on('relay-probe', ops.probe);
  }

  return { topHtml, opsHtml, bind };
})();
