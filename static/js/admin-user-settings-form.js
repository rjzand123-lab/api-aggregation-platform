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
  function build(u) {
    return `
      <div class="modal" style="max-width:520px;">
        <button class="modal-close" data-close>×</button>
        <h3>设置 · ${T(u.username)}</h3>
        <p class="modal-sub">ID ${+u.id} · 注册于 ${T(u.created_at || '—')}</p>

        <div class="usec">
          <label style="margin-top:0;">等级 <span class="fld-tip">决定该用户可勾选的密钥档位</span></label>
          <select id="uset-level" title="${T('可勾档位：' + KeyTiers.describe(KeyTiers.allowedMask(+u.level)))}">
            ${levelOptions(+u.level)}
          </select>
          <p class="hint" id="uset-level-tip">可勾档位：${T(KeyTiers.describe(KeyTiers.allowedMask(+u.level)))}</p>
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
          <label style="margin-top:0;">资金 <span class="fld-tip">余额 ¥${T(money(u.balance))}（其中赠送 ¥${T(money(u.granted_balance))}）</span></label>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="button" class="btn primary sm" id="uset-adjust">充值 / 赠送</button>
            <button type="button" class="btn ghost sm" id="uset-reduce">扣减余额</button>
            <button type="button" class="btn ghost sm" id="uset-logs">余额流水</button>
            <button type="button" class="btn ghost sm" id="uset-quota">密钥消费封顶</button>
          </div>
        </div>

        <div class="usec">
          <label style="margin-top:0;">额外额度
            <span class="fld-tip">临时开放更高档位 + token 封顶，用完自动回落</span></label>
          <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;">
            <button type="button" class="btn ghost sm" id="uset-grant">配置额外额度</button>
            <span id="uset-grant-badge" class="muted" style="font-size:13px;"></span>
          </div>
        </div>

        <div class="usec">
          <label style="margin-top:0;">密钥与源</label>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="button" class="btn ghost sm" id="uset-sources">查看接入的 API 源（${+u.source_n || 0} 个）</button>
          </div>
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

  return { build, levelOptions, money };
})();
