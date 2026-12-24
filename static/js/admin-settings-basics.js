/* ============================================================
   管理后台 · 系统设置 / 基础卡片（admin-settings-basics.js）
   职责：渲染「表单一类」卡片——会话安全 / 营销激励 / 调试模式 / 请求载荷记录 /
         用户自建渠道 / 客户端身份句改写 / 模型命名模式。（界面字号卡片在 admin-settings-ui.js。）
   用法：admin-settings.js 调 xxxCard(数据) 取 HTML，拼进 AdminSettingsLayout.shell() 的分组里，
        再由 admin-settings.js 统一绑定事件（事件仍在主文件，卡片本身无状态）。
   安全：所有动态文案经 App.esc 转义；数字字段仅作 value 属性用（+v 强转，避免注入）。
   依赖：common.js（App.esc）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

const AdminSettingsBasics = (() => {

  const T = App.esc;

  /** 字节数 → 可读体积（与日志页口径一致） */
  const fmtBytes = n => {
    n = +n || 0;
    if (n >= 1073741824) return (n / 1073741824).toFixed(2) + ' GB';
    if (n >= 1048576) return (n / 1048576).toFixed(2) + ' MB';
    if (n >= 1024) return (n / 1024).toFixed(1) + ' KB';
    return n + ' B';
  };

  // ---------- 会话安全（安全与调试） ----------
  /** 会话安全：管理端/个人中心各自独立的空闲超时 */
  function sessionCard(d) {
    return `
    <div class="card">
      <b>会话安全</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        管理端与个人中心各自独立的会话空闲超时：超过设定分钟数没有任何操作即自动登出
        （最小 1 分钟，默认 120）。适用于共用电脑或公网环境，降低会话被他人继续使用的风险。
      </p>
      <form id="idle-form" style="display:flex;gap:10px;align-items:flex-start;">
        <!-- 浮动标签：input 在前、label 紧随其后，placeholder 必须是一个空格 -->
        <div class="ff" style="flex:1;">
          <input type="number" name="minutes" min="1" max="10080" value="${+d.idle_timeout}" placeholder=" " required>
          <label>空闲超时（分钟）</label>
        </div>
        <button class="btn primary" type="submit">保存会话设置</button>
      </form>
    </div>`;
  }

  // ---------- 营销激励（资金与激励） ----------
  /** 营销激励：注册赠额 + 每日签到（配置存 settings 表） */
  function marketingCard(m) {
    return `
    <div class="card">
      <b>营销激励</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        注册赠额：新用户注册成功后自动入账（计入赠送余额，扣费优先扣赠送）。<b>0 = 不送。</b><br>
        每日签到：登录用户在「我的钱包」页每日可签到一次，金额在设置区间内随机。
      </p>
      <form id="marketing-form" style="display:grid;gap:12px;">
        <div class="ff">
          <input type="number" name="signup_bonus" min="0" max="1000" step="0.01" value="${m.signup_bonus}" placeholder=" ">
          <label>注册赠额（元）</label>
        </div>
        <div style="display:flex;gap:16px;align-items:center;">
          <label style="display:flex;align-items:center;gap:6px;margin:0;">
            <input type="checkbox" name="checkin_enabled" ${m.checkin_enabled ? 'checked' : ''}>
            开启每日签到
          </label>
        </div>
        <div style="display:flex;gap:10px;">
          <div class="ff" style="flex:1;">
            <input type="number" name="checkin_min" min="0" max="100" step="0.01" value="${m.checkin_min}" placeholder=" ">
            <label>签到金额下限（元）</label>
          </div>
          <div class="ff" style="flex:1;">
            <input type="number" name="checkin_max" min="0" max="100" step="0.01" value="${m.checkin_max}" placeholder=" ">
            <label>签到金额上限（元）</label>
          </div>
        </div>
        <div>
          <div class="ff">
            <input type="number" name="grant_expire_days" min="0" max="3650" step="1" value="${m.grant_expire_days ?? 0}" placeholder=" ">
            <label>赠送额度默认有效期（天）</label>
          </div>
          <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
            <b>0 = 永久有效。</b>只影响<b>以后新发</b>的赠送（注册赠额、签到、后台赠送）里
            <b>没有单独指定有效期</b>的那些。<br>
            单笔赠送在后台选的天数/日期<b>优先</b>于这里的默认值；
            <b>已经发出去的赠送批次一律不改</b>（否则等于单方面缩短已承诺的权益）。
          </p>
        </div>
        <div>
          <div class="ff">
            <input type="number" name="topup_bonus_percent" min="0" max="100" step="0.01" value="${m.topup_bonus_percent ?? 1.5}" placeholder=" ">
            <label>充值加送比例（%）</label>
          </div>
          <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
            用户每充一笔，除本金外再按这个比例多送一笔余额，<b>0 = 不送</b>。<br>
            例：填 <b>1.5</b>，充 100 元到账 101.5 元（100 本金 + 1.5 加送）。<br>
            <b>加送的和本金一样计入充值余额</b>：不过期、可用于买包，退款时一并按
            实付金额与未消费余额核算。<br>
            改动只影响<b>之后的充值</b>，已经送出去的钱不动。
          </p>
        </div>
        <button class="btn primary" type="submit">保存营销激励</button>
      </form>
    </div>`;
  }

  // ---------- 调试模式（安全与调试） ----------
  /** 调试模式：统一调试开关（common/debug.php） */
  function debugCard(g) {
    return `
    <div class="card">
      <b>调试模式</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        打开后，页面右下角会出现错误浮层，逐条列出<b>级别 / 文件:行号 / 消息 / 堆栈</b>，
        API 请求写入 <code>runtime/debug.log</code>。关闭后错误只进 PHP 日志，用户看不到任何细节。
        <b>排障完务必关掉</b>：开着会把内部路径暴露给自己（仅管理员可见，普通用户无此页面）。
      </p>
      <div style="display:flex;align-items:center;gap:14px;flex-wrap:wrap;">
        <label class="sw">
          <input type="checkbox" id="debug-switch" ${+g.enabled ? 'checked' : ''}>
          <span class="sw-track"><span class="sw-knob"></span></span>
          <span class="sw-label">当前：${+g.enabled ? '已开启' : '已关闭'}</span>
        </label>
        <button class="btn" id="debug-clear" type="button">清空 debug.log</button>
        <span class="sw-note">日志 ${(+g.log_bytes / 1024).toFixed(1)} KB · 配置文件默认：${+g.config_default ? '开' : '关'}</span>
      </div>
      <div style="margin-top:14px;padding-top:12px;border-top:1px solid var(--line-soft);">
        <label class="sw">
          <input type="checkbox" id="debug-session-switch" ${+g.session_observe ? 'checked' : ''}>
          <span class="sw-track"><span class="sw-knob"></span></span>
          <span class="sw-label">记录会话头观测：${+g.session_observe ? '已开启' : '已关闭'}</span>
        </label>
        <p class="sw-note" style="display:block;margin:8px 0 0;line-height:1.7;">
          这是「会话粘性」的排查信息：<b>每一次调用</b>都会写一条（发了哪些会话头、
          指纹前 8 位、命中哪个源）。<br>
          因为它每次调用都写，而真正的错误是偶发的，两者混在一起时错误会被淹没——
          所以<b>默认关闭</b>。只在排查「同一会话老是换密钥」时临时打开。<br>
          浮层面板里也按类别分了勾选，即使这里开着，也可以只在需要时勾上「会话观测」。
        </p>
      </div>
    </div>`;
  }

  // ---------- 请求载荷记录（数据与诊断） ----------
  /** 请求载荷记录：开启才落盘完整请求体 */
  function payloadCard(pl) {
    return `
    <div class="card">
      <b>请求载荷记录</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        开启后，每次 /v1 请求的<b>完整请求体</b>与上游错误体会压缩落到
        <code>runtime/logs/payload/</code>，请求日志页每行出现「查看请求」，可回看那次对话上游实际收到的参数。
        <b>默认关闭</b>：单条载荷常有 MB 级（一个长对话约 1.4MB），记录属于纯排障开销。
        关闭后不再记录新载荷，<b>历史已落盘的文件不受影响</b>；需要清理可在请求日志页用「清理日志」按保留期一并删除。
        <br>开启时保证<b>不截断</b>：正文完整落盘（文件无大小上限），落盘失败降级写库时超长内容自动分段存储，绝不切掉 JSON 尾部参数。
      </p>
      <div style="display:flex;align-items:center;gap:14px;flex-wrap:wrap;">
        <label class="sw">
          <input type="checkbox" id="payload-switch" ${+pl.enabled ? 'checked' : ''}>
          <span class="sw-track"><span class="sw-knob"></span></span>
          <span class="sw-label">当前：${+pl.enabled ? '已开启' : '已关闭'}</span>
        </label>
        <span class="sw-note">已落盘 ${+pl.files || 0} 个文件 · 占用 ${fmtBytes(pl.bytes)}</span>
      </div>
    </div>`;
  }

  // ---------- 用户自建渠道（接入与模型） ----------
  /** 用户自建渠道：是否进入平台调度 + 账号主收益比例 */
  function userSourceCard(us) {
    us = us || {};
    const use = +us.use_user_sources === 1;
    const pct = (us.payout_percent === null || us.payout_percent === undefined) ? 0 : +us.payout_percent;
    return `
    <div class="card">
      <b>用户自建渠道</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        用户可自建反代渠道。默认关闭时，用户添加的账号只供本人使用，不进入平台调度池；
        打开后平台调度可使用用户添加的账号。用户使用自己的渠道时，按模型价格 × 1% 从余额扣平台服务费。<br>
        平台请求用到他人渠道时，按下方比例给账号主结算收益；<b>0 = 不给</b>（默认）。
      </p>
      <form id="user-source-form" style="display:grid;gap:12px;">
        <label class="sw" style="display:flex;align-items:center;gap:8px;margin:0;">
          <input type="checkbox" id="user-source-use" ${use ? 'checked' : ''}>
          <span class="sw-track"><span class="sw-knob"></span></span>
          <span class="sw-label">使用用户添加的账号：${use ? '已开启' : '已关闭'}</span>
        </label>
        <div class="ff" style="max-width:320px;">
          <input type="number" name="payout_percent" min="0" max="100" step="1" value="${pct}" placeholder=" ">
          <label>账号主收益比例（%，0 = 不给）</label>
        </div>
        <button class="btn primary" type="submit">保存用户渠道设置</button>
      </form>
    </div>`;
  }

  // ---------- 客户端身份句改写（接入与模型） ----------
  /** 按渠道勾选：system/developer 里命中身份句时按内置规则改写（默认全部反代渠道） */
  function promptUnflagCard(pu) {
    const channels = (pu && pu.channels) || [];
    if (!channels.length) {
      return `
    <div class="card">
      <b>客户端身份句改写</b>
      <p style="margin:8px 0 0;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        渠道列表读取失败，请刷新页面后重试。
      </p>
    </div>`;
    }
    const boxes = channels.map(c => `
        <label style="display:inline-flex;align-items:center;gap:6px;margin:0;min-height:32px;cursor:pointer;">
          <input type="checkbox" class="prompt-unflag-ch" value="${T(c.id)}" ${c.enabled ? 'checked' : ''}>
          <span>${T(c.name)}${c.relay ? ' <span style="color:var(--ink-dim);font-size:var(--fs-1, 11px);">反代</span>' : ''}</span>
        </label>`).join('');
    return `
    <div class="card span-2" id="prompt-unflag-card">
      <b>客户端身份句改写</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        发给上游前，勾选渠道的 <b>system / developer</b> 消息里如果出现客户端身份句
        （如 <code>You are an AI agent powered by DeepSeek Harness.</code>），会按内置规则改写为普通表述，
        避免上游排队（如 Qoder 的 10605）或拒答；<b>不改用户消息</b>。
        默认勾选全部反代渠道；普通协议默认不勾，可按需开启。
      </p>
      <form id="prompt-unflag-form">
        <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:8px;">${boxes}</div>
        <button class="btn primary" type="submit" style="margin-top:14px;">保存改写渠道</button>
      </form>
    </div>`;
  }

  // ---------- 模型命名模式（接入与模型） ----------
  /** 模型命名模式：决定 /v1/models 模型 ID 前缀样式 */
  function namingCard(radiosHtml, previewHtml) {
    return `
    <div class="card span-2">
      <b>模型命名模式</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        决定 <code>/v1/models</code> 里所有模型 ID 的前缀样式，切换后<b>全局立即生效</b>（settings 无缓存）。
        旧客户端兼容期内照常可用：<code>free/mid/high/paid</code> 始终能被解析，不必连夜改配置；
        新客户端请按下方所选模式的示例调用。模型名变更不影响费率/标签（库中存的是不含前缀的裸名）。
      </p>
      <div id="naming-radios" style="display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:8px;">${radiosHtml}</div>
      <div style="margin:14px 0 4px;font-size:var(--fs-1, 11px);color:var(--ink-dim);">当前模式示例（取自启用源真实模型）：</div>
      <div id="naming-preview" style="display:flex;gap:8px;flex-wrap:wrap;">${previewHtml}</div>
      <button class="btn primary" id="naming-save" style="margin-top:14px;">保存命名模式</button>
    </div>`;
  }


  // uiCard 已拆到 admin-settings-ui.js（AdminSettingsUI.card）：那张卡从一组单选
  // 变成四组小节后，与本文件的会话/营销/调试开关不是同一件事，留在这里只是让
  // 下次改字号的人先翻过三张卡片。
  return { sessionCard, marketingCard, debugCard, payloadCard, userSourceCard, promptUnflagCard, namingCard, fmtBytes };
})();
