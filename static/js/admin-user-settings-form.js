/* ============================================================
   管理后台 · 用户 · 「设置」弹窗表单构建
   本文件从 admin-user-settings.js 拆出，原文件超 200 行硬上限。
   职责：把用户行拼成设置弹窗的 HTML（等级 / 状态 / 资金 / 额外额度 /
         密钥与源 / 重置密码），只做构建，不绑事件、不发请求。
   依赖：key-tiers.js（KeyTiers）、common.js（App.esc）
   ============================================================ */
'use strict';

const AdminUserSettingsForm = (() => {
  const T = App.esc;
  const money = (n, d = 4) => (+n || 0).toFixed(d);
  // 充值余额 clamp ≥0（与后端 BillingWallet 同口径）；billing-util 先于本文件加载
  const topupOf = u => Math.max(0, (+u.balance || 0) - (+u.granted_balance || 0));

  /** 等级下拉：文案取自 KeyTiers.LEVELS，不硬编码 */
  function levelOptions(level) {
    return KeyTiers.LEVELS.map((name, i) =>
      `<option value="${i}"${+level === i ? ' selected' : ''}>${T(name)}</option>`).join('');
  }

  /**
   * 构建设置弹窗 HTML
   * @param {object} u 用户行（含 balance/granted_balance 等）
   * @returns {string}
   */
  // 反代渠道清单（与后端 app.RelayProtocolList 保持同一集合与顺序）
  //
  // 只列 id + 展示名：默认 URL / 凭据说明属于「建源时」的信息，
  // 授权弹窗里不需要（多列一屏放不下，也没人靠它决策）。
  //
  // 2026-12-11：收敛为四套在营渠道。kiro / qwen-code / iflow / gemini-cli
  // 线上零配置，故不再出现在授权勾选里。这里删项只影响「能不能授权」，
  // 不影响存量源运行（后端 RelayProtocols() 仍认全部八套）。
  const RELAY_PROTO_OPTS = [
    ['workbuddy', 'WorkBuddy'],
    ['trae', 'Trae'],
    ['qoder', 'Qoder'],
    ['doubao', '豆包'],
  ];

  /** 已授权的协议集合（后端回 relay_protocols 逗号串） */
  function relayPicked(u) {
    const raw = String(u && u.relay_protocols ? u.relay_protocols : '');
    return raw.split(',').map(x => x.trim()).filter(Boolean);
  }

  /** 反代渠道多选框 */
  function relayProtoChecks(u) {
    const picked = relayPicked(u);
    return RELAY_PROTO_OPTS.map(([v, t]) =>
      '<label class="tier-check" style="display:inline-flex;align-items:center;gap:6px;margin:0;">' +
      '<input type="checkbox" class="uset-relay-proto" value="' + v + '"' +
      (picked.indexOf(v) >= 0 ? ' checked' : '') + '> ' + T(t) + '</label>'
    ).join('');
  }

  function build(u) {
    return `
      <div class="modal" style="max-width:520px;">
        <button class="modal-close" data-close>×</button>
        <h3>设置 · ${T(u.username)}</h3>
        <p class="modal-sub">ID ${+u.id} · 注册于 ${T(u.created_at || '—')}</p>

        <div class="usec">
          <label style="margin-top:0;">可建密钥档位 <span class="fld-tip">决定他能建多高的密钥；低于该档的调用按跨档倍率加价</span></label>
          <select id="uset-level" title="${T('自带档位：' + KeyTiers.describe(KeyTiers.allowedMask(+u.key_tier_level)))}">
            ${levelOptions(+u.key_tier_level)}
          </select>
          <p class="hint" id="uset-level-tip">自带档位：${T(KeyTiers.describe(KeyTiers.allowedMask(+u.key_tier_level)))}</p>
          <p class="hint">账号等级恒为「付费」，不再参与定价。此处调的是<b>密钥档位</b>：
          给到「最高」等于免除该用户的全部跨档加价。</p>
        </div>

        <div class="usec">
          <label style="margin-top:0;">免限速 <span class="fld-tip">开启后该账号不受每分钟限速约束</span></label>
          <div style="display:flex;align-items:center;gap:10px;margin-bottom:6px;">
            <label class="switch" style="display:inline-flex;align-items:center;gap:8px;cursor:pointer;">
              <input type="checkbox" id="uset-rpm-unlimited" ${+u.rpm_unlimited ? 'checked' : ''}>
              <span>该账号免限速</span>
            </label>
          </div>
          <p class="hint">仅对单个账号生效。用于运营/内部测试号——不要给普通付费用户开，
            那等于让他绕过全站限流保护。</p>
        </div>

        <div class="usec">
          <label style="margin-top:0;">反代渠道权限 <span class="fld-tip">勾选后该用户才能创建对应渠道的源</span></label>
          <div id="uset-relay-proto-box" style="display:flex;flex-wrap:wrap;gap:6px 16px;margin-bottom:6px;">
            ${relayProtoChecks(u)}
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="button" class="btn ghost sm" id="uset-relay-all">全选</button>
            <button type="button" class="btn ghost sm" id="uset-relay-none">全不选</button>
          </div>
          <p class="hint" style="margin:6px 0 0;">反代渠道需要托管用户自己的上游账号凭据，并代其登录、签到、查积分，
            因此默认关闭、需逐个渠道授予。一个都不勾 = 关闭该能力。</p>
        </div>

        <div class="usec">
          <label style="margin-top:0;">状态</label>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="button" class="btn ghost sm" id="uset-toggle">
              ${+u.enabled ? '停用该用户（密钥立即失效）' : '启用该用户'}
            </button>
          </div>
        </div>

        <div class="usec">
          <label style="margin-top:0;">资金 <span class="fld-tip">余额 ¥${T(money(u.balance))}（充值 ¥${T(money(topupOf(u)))} / 赠送 ¥${T(money(u.granted_balance))}）</span></label>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="button" class="btn primary sm" id="uset-adjust">充值 / 赠送</button>
            <button type="button" class="btn ghost sm" id="uset-reduce">扣减余额</button>
            <button type="button" class="btn ghost sm" id="uset-convert">额度互转</button>
            <button type="button" class="btn ghost sm" id="uset-logs">余额流水</button>
            <button type="button" class="btn ghost sm" id="uset-audit">资金账本</button>
            <button type="button" class="btn ghost sm" id="uset-quota">密钥消费封顶</button>
          </div>
        </div>

        <div class="usec">
          <label style="margin-top:0;">额外额度
            <span class="fld-tip">临时开放更高档位 + token 封顶，用完自动回落</span></label>
          <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;">
            <button type="button" class="btn ghost sm" id="uset-grant">配置额外额度</button>
            <span id="uset-grant-badge" class="muted" style="font-size:var(--fs-1, 11px);"></span>
          </div>
        </div>

        <div class="usec">
          <label style="margin-top:0;">密钥与源</label>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="button" class="btn ghost sm" id="uset-sources">查看接入的 API 源（${+u.source_n || 0} 个）</button>
            <button type="button" class="btn ghost sm" id="uset-bindings">绑定的上游账号</button>
          </div>
          <p class="hint" style="margin:6px 0 0;">「绑定的上游账号」= 该用户贡献给本站的上游密钥。
            生效时他调用这些账号不扣额度包、只按模型价 ×0.1 收平台服务费。</p>
        </div>

        <div class="usec">
          <label style="margin-top:0;">重置密码</label>
          <form id="uset-pass">
            <div class="ff">
              <input type="password" name="password" placeholder=" " required>
              <label>新密码</label>
            </div>
            <p class="ff-hint">8-72 位，须同时包含字母和数字</p>
            <button type="submit" class="btn ghost sm" style="margin-top:8px;">重置密码</button>
          </form>
        </div>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>关闭</button>
        </div>
      </div>`;
  }

  return { build, levelOptions, money, RELAY_PROTO_OPTS, relayProtoChecks };
})();
