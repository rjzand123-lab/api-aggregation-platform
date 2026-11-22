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
   * 操作区：模型目录 / 档位实测。
   *
   * 积分查询不走这里——它已并入「账号凭据」区每一行账号的右侧（见
   * SourceAccountInfo）：查出来的余额就近显示在该账号旁边，而不是在
   * 面板底部单开一块，用户不用在"哪个号"和"多少积分"之间来回对照。
   *
   * 布局改版要点（原版是四个按钮裸露堆叠，结果只有一行灰色小字）：
   *   1. 两个操作各成一个分区，带标题与说明，不再让用户猜每个按钮干什么；
   *   2. 提示区统一 .relay-tip 样式，成功/失败用色区分，不再是同一种灰。
   */
  const opsHtml = () => `
    <div class="fsec">
      <div class="fsec-h">
        <div class="fsec-t">
          <b>模型目录</b>
          <span>从上游拉取可用模型（含积分倍率，越低越便宜）；结果写入下方「支持模型」区</span>
        </div>
      </div>
      <button type="button" class="btn ghost" id="relay-fetch-models" style="width:100%;">获取模型列表（含倍率）</button>
      <div id="relay-probe-tip" class="relay-tip" style="display:none;"></div>
    </div>
    <div class="fsec">
      <div class="fsec-h">
        <div class="fsec-t">
          <b>设备身份</b>
          <span>每个账号登录后自动生成一组专属设备号（互不相同）；被上游风控时可为该账号换一组新的</span>
        </div>
      </div>
      <div id="relay-device-box" class="relay-callout">
        <p class="hint" id="relay-device-tip" style="margin:0;">
          点「查积分」定位到具体账号后，可在此为该账号更换设备号。
        </p>
        <div class="row" style="margin-top:8px;">
          <div>
            <label>目标账号</label>
            <select id="relay-device-account"></select>
          </div>
          <div>
            <label>&nbsp;</label>
            <button type="button" class="btn ghost" id="relay-device-reset" style="width:100%;">随机更换设备号</button>
          </div>
        </div>
        <p class="hint" id="relay-device-result" style="margin:8px 0 0;display:none;"></p>
      </div>
    </div>
    <div class="fsec">
      <div class="fsec-h">
        <div class="fsec-t">
          <b>自动化</b>
          <span>积分多久刷新一次、是否自动签到以及签到时间策略</span>
        </div>
      </div>
      <div class="row">
        <div>
          <label>积分刷新间隔</label>
          <select id="relay-credits-interval">
            <option value="300">5 分钟（推荐）</option>
            <option value="600">10 分钟</option>
            <option value="1200">20 分钟</option>
            <option value="1800">30 分钟</option>
            <option value="3600">1 小时</option>
            <option value="custom">自定义…</option>
          </select>
        </div>
        <div id="relay-credits-custom-wrap" style="display:none;">
          <label>自定义（分钟）</label>
          <input type="number" id="relay-credits-custom" min="1" max="1440" value="5">
        </div>
      </div>
      <p class="hint" id="relay-credits-interval-tip" style="margin:6px 0 0;"></p>
      <div class="row" style="margin-top:10px;">
        <div>
          <label>自动签到</label>
          <select id="relay-checkin-mode">
            <option value="off">关闭（仅手动）</option>
            <option value="fixed">开启 · 固定时间</option>
            <option value="random">开启 · 当日 00:00–23:59 内随机</option>
          </select>
        </div>
        <div id="relay-checkin-fixed-wrap" style="display:none;">
          <label>每天签到时间</label>
          <input type="time" id="relay-checkin-time" value="09:00">
        </div>
      </div>
      <p class="hint" id="relay-checkin-mode-tip" style="margin:6px 0 0;"></p>
    </div>`;

  /** 把操作区按钮接到 RelayOps（每次重绘后重新接，旧 DOM 已丢弃） */
  function bind(ops) {
    const on = (id, fn) => { const el = document.getElementById(id); if (el) el.addEventListener('click', fn); };
    on('relay-login', ops.login);
    on('relay-fetch-models', ops.fetchModels);
    on('relay-probe', ops.probe);
    // 模型区内的「实测思考档位」按钮（位置按用户要求放在一键测速之前）
    on('relay-probe-inline', ops.probe);
    // 设备号与自动化设置
    if (ops.bindDevice) ops.bindDevice();
    if (ops.bindAutomation) ops.bindAutomation();
  }

  return { topHtml, opsHtml, bind };
})();
