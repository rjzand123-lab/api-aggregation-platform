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

  /** 媒体能力操作区：生图/生视频/联网搜索（双端可用，均为显式付费操作） */
  const mediaHtml = () => `
    <div class="fsec">
      <div class="fsec-h">
        <div class="fsec-t">
          <b>付费能力</b>
          <span>生图、生视频与联网搜索都会消耗该账号积分，按次计费</span>
        </div>
      </div>
      <div class="row" style="margin-top:10px;">
        <div><button type="button" class="btn ghost" id="relay-wb-draw" style="width:100%;">文生图</button></div>
        <div><button type="button" class="btn ghost" id="relay-wb-video" style="width:100%;">文生视频</button></div>
        <div><button type="button" class="btn ghost" id="relay-wb-search" style="width:100%;">联网搜索</button></div>
      </div>
    </div>`;

  /** 自动化操作区（仅管理端；用户端不渲染） */
  const autoHtml = () => (typeof window !== 'undefined' && window.__relayUserSide) ? '' : `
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
      <div class="row" style="margin-top:10px;">
        <div>
          <label>历史思考回放</label>
          <select id="relay-wb-thinking">
            <option value="1" selected>剥离（默认，省 token）</option>
            <option value="0">保留（模型可见自己以前的思考）</option>
          </select>
        </div>
      </div>
      <div class="row" style="margin-top:10px;">
        <div><button type="button" class="btn ghost" id="relay-wb-benefits" style="width:100%;">查看权益活动</button></div>
        <div><button type="button" class="btn primary" id="relay-wb-claim-gift" style="width:100%;">领取新人礼</button></div>
      </div>
      <p class="hint" id="relay-wb-benefits-tip" style="margin:6px 0 0;display:none;"></p>
    </div>`;

  const opsHtml = () => mediaHtml() + autoHtml();

  /** 把操作区按钮接到 RelayOps（每次重绘后重新接，旧 DOM 已丢弃） */
  function bind(ops) {
    const on = (id, fn) => { const el = document.getElementById(id); if (el) el.addEventListener('click', fn); };
    on('relay-login', ops.login);
    // 「实测思考档位」按钮在「支持模型」区，作用于模型列表
    on('relay-probe-inline', ops.probe);
    // 自动化设置（积分刷新间隔 / 自动签到）——仅管理端；用户端不渲染也不请求
    if (!(typeof window !== 'undefined' && window.__relayUserSide) && ops.bindAutomation) ops.bindAutomation();
    // 媒体能力（生图/生视频/搜索）
    on('relay-wb-draw', () => { if (ops.openDraw) ops.openDraw(); });
    on('relay-wb-video', () => { if (ops.openVideo) ops.openVideo(); });
    on('relay-wb-search', () => { if (ops.openSearch) ops.openSearch(); });
    // 历史思考回放开关（仅管理端，全局设置）
    const thSel = document.getElementById('relay-wb-thinking');
    if (thSel && typeof Api !== 'undefined') {
      Api.call('/api/admin?route=relay_wb_thinking', { method: 'POST', body: {}, csrf: true })
        .then(r => { thSel.value = r.drop ? '1' : '0'; })
        .catch(() => {});
      thSel.addEventListener('change', async () => {
        try {
          await Api.call('/api/admin?route=relay_wb_thinking', { method: 'POST', body: { drop: thSel.value === '1' }, csrf: true });
          App.flash(thSel.value === '1' ? '已保存：剥离历史思考' : '已保存：保留历史思考');
        } catch (e) { App.flash('保存失败：' + e.message, true); }
      });
    }
    // 权益活动：查看 + 领取（领取会改变账号状态，显式点击才发）
    const benTip = document.getElementById('relay-wb-benefits-tip');
    const credOf = () => (ops.currentCred ? ops.currentCred() : '');
    on('relay-wb-benefits', async () => {
      const cred = credOf();
      if (!cred) { App.flash('请先登录或粘贴凭据', true); return; }
      try {
        const r = await ops.call('wb_benefits', { credential: cred });
        const list = Array.isArray(r.benefits) ? r.benefits : [];
        if (benTip) {
          benTip.style.display = 'block';
          benTip.textContent = list.length
            ? list.map(b => (b.kind === 'gift' ? '新人礼' : '补偿权益') + '：' + (b.claimed ? '已领取' : (b.active ? '可领取' : '未生效')) + (b.credit_num ? '（' + b.credit_num + ' 积分）' : '')).join('；')
            : '该账号没有权益活动';
        }
      } catch (e) { App.flash('查询权益失败：' + e.message, true); }
    });
    on('relay-wb-claim-gift', async () => {
      const cred = credOf();
      if (!cred) { App.flash('请先登录或粘贴凭据', true); return; }
      try {
        const r = await ops.call('wb_benefit_claim', { credential: cred, kind: 'gift' });
        App.flash(r.message || '已处理', r.state === 'unsupported' || r.state === 'inactive');
      } catch (e) { App.flash('领取失败：' + e.message, true); }
    });
  }

  return { topHtml, opsHtml, bind };
})();
