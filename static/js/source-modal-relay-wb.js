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
            <option value="cn" selected>国区（copilot.tencent.com）</option>
            <option value="global">国际版（workbuddy.ai）</option>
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
   * 操作区：自动化设置（积分刷新间隔 / 自动签到）。
   *
   * 2026-11-23 精简（需求第 10 条）：
   *   - 「模型目录」区已移除。它的唯一作用是拉模型列表，而「支持模型」区
   *     本来就有「获取模型列表」按钮，走的是同一个后端接口
   *     （source_fetch_models → app.ProbeModels，内部按协议分派）。
   *     两处入口做同一件事，反而让人以为它们拉的不是同一份目录。
   *   - 「设备身份」区已移除。它要求先在下拉里选账号再点按钮，而每个账号
   *     现在**自己那一行**就有「设备身份」按钮（见 SourceAccountDevice），
   *     定位更准（不会选错号），也不必先「查积分」才能知道有哪些账号。
   *   - 「实测思考档位」按钮保留在「支持模型」区（它作用于模型列表）。
   */
  const opsHtml = () => `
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
    // 「实测思考档位」按钮在「支持模型」区，作用于模型列表
    on('relay-probe-inline', ops.probe);
    // 自动化设置（积分刷新间隔 / 自动签到）
    if (ops.bindAutomation) ops.bindAutomation();
  }

  return { topHtml, opsHtml, bind };
})();
