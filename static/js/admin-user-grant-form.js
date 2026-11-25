/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗表单构建
   本文件从 admin-user-grant.js 拆出，原文件超 200 行硬上限。
   职责：把后端现状（grant / base_mask / deduct_modes）拼成弹窗 HTML，
         含档位勾选、额度与扣费、有效期、密钥消耗明细占位、底部按钮。
         只做「构建」，不绑事件、不发请求。
   依赖：key-tiers.js（KeyTiers）、admin-user-grant-util.js
   ============================================================ */
'use strict';

const AdminUserGrantForm = (() => {
  const { T, TIERS, num, badge } = AdminUserGrantUtil;

  /**
   * 构建弹窗 HTML
   * @param {object} u 用户行
   * @param {object} d user_grant_get 返回的现状
   * @returns {string}
   */
  function build(u, d) {
    const g = d.grant || {};
    const baseMask = +d.base_mask || 0;
    const curMask = +g.tier_mask || 0;
    const modes = d.deduct_modes || [];
    const curMode = g.exists ? +g.deduct_mode : +d.default_deduct_mode;

    // 档位复选框：本来就有权限的档位置灰（但可见，让管理员看清现状）。
    //
    // 用「位值」而不是「序号」做 checkbox value：反代不是第 5 个模型档位，
    // 而是 bit4=16（见后端 GrantMaskAll）。用序号会让 4 与 bit2 的高级档
    // 冲突，勾反代等于勾高级。
    const tierBoxes = TIERS.map(t => {
      const owned = (baseMask & t.bit) !== 0;
      const checked = (curMask & t.bit) !== 0 || owned;
      // 反代本来就需要等级 >= 4，等级不够时 base_mask 不含该位 → owned=false
      const tip = owned
        ? (t.is_relay ? '该用户等级本来就能用反代' : '该等级本来就能用这一档')
        : (t.is_relay ? '勾选后该用户可创建反代密钥（受 token 额度限制，用完自动收回）' : '勾选后额外开放这一档');
      return `<label class="tier-check${owned ? ' is-off' : ''}"
        style="display:inline-flex;align-items:center;gap:6px;margin:0 14px 8px 0;"
        title="${tip}">
        <input type="checkbox" value="${t.bit}"${checked ? ' checked' : ''}${owned ? ' disabled' : ''}> ${T(t.name)}
        ${t.is_relay ? '<span class="muted" style="font-size:11px;">渠道类型</span>' : ''}
        ${owned ? '<span class="muted" style="font-size:11px;">（本来就有）</span>' : ''}
      </label>`;
    }).join('');

    const modeOpts = modes.map(m =>
      `<option value="${+m.v}"${+m.v === curMode ? ' selected' : ''}>${T(m.name)}</option>`).join('');

    // 剩余量进度条：不限量时不显示进度条（无意义）
    const pct = Math.max(0, Math.min(100, +g.percent || 0));
    const bar = g.exists && !g.unlimited ? `
      <div style="margin:8px 0 4px;height:8px;border-radius:4px;background:rgba(255,255,255,.08);overflow:hidden;">
        <div style="height:100%;width:${pct}%;border-radius:4px;
          background:${pct >= 90 ? '#ff6b6b' : pct >= 70 ? '#ffa94d' : '#4dd4ac'};"></div>
      </div>
      <p class="hint" style="margin:0 0 10px;">已用 ${T(num(g.token_used))} / ${T(num(g.token_limit))}
        （${pct}%），剩余 ${T(num(g.token_remain))}</p>` : (g.exists ? `
      <p class="hint" style="margin:8px 0 10px;">已用 ${T(num(g.token_used))}，本额度<b>不限量</b></p>` : '');

    const statusLine = g.exists
      ? `<p class="hint" style="margin:0 0 10px;">当前状态：${badge(g.status, g.status_name)}
           ${g.expire_at ? '· 到期 ' + T(g.expire_at) : '· 永不过期'}
           · 扣费：${T(g.deduct_name)}</p>`
      : `<p class="hint" style="margin:0 0 10px;">该用户当前<b>没有</b>额外额度，仅能使用「${T(KeyTiers.describe(baseMask))}」档。</p>`;

    return `
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>额外额度 · ${T(u.username)}</h3>
        <p class="modal-sub">当前等级：${T(d.level_name || KeyTiers.levelName(d.level))}
          （本来可用：${T(KeyTiers.describe(baseMask))}）</p>

        ${statusLine}
        ${bar}

        <div class="usec">
          <label style="margin-top:0;">额外开放的档位
            <span class="fld-tip">勾选后该用户可调用这些档位上的任意模型</span></label>
          <div id="ugrant-tiers">${tierBoxes}</div>
        </div>

        <div class="usec">
          <!-- 分节标题保留（用于把「额度/扣费/有效期」几组分开），
               字段本身的说明交给浮动标签，避免同一句话出现两遍 -->
          <label style="margin-top:0;">额度与扣费</label>
          <div class="ff">
            <input type="number" id="ugrant-limit" min="0" step="1000"
              value="${g.exists ? +g.token_limit : 1000000}" placeholder=" ">
            <label>token 总额度</label>
          </div>
          <p class="ff-hint">0 = 不限量；用完自动回落到原等级。例：1000000</p>
          <div class="ff" style="margin-top:12px;">
            <select id="ugrant-mode">${modeOpts}</select>
            <label>扣费模式</label>
          </div>
          <p class="hint" style="margin:6px 0 0;">半价 = 按模型原价的 50% 结算（峰谷各按其时段单价）；等级折扣与它取较低者。</p>
        </div>

        <div class="usec">
          <label style="margin-top:0;">有效期</label>
          <div class="ff" style="max-width:180px;">
            <input type="number" id="ugrant-days" min="0" max="3650"
              value="${d.default_expire_days || 7}" placeholder=" ">
            <label>有效天数</label>
          </div>
          <p class="ff-hint">天后到期（0 = 永不过期）</p>
        </div>

        <div class="usec">
          <label style="margin-top:0;">密钥消耗明细
            <span class="fld-tip">哪把密钥在花这份额度</span></label>
          <div id="ugrant-usage" class="muted" style="font-size:13px;">加载中…</div>
        </div>

        <div class="modal-actions" style="flex-wrap:wrap;gap:8px;">
          ${g.exists ? '<button type="button" class="btn ghost sm" id="ugrant-reset">清零已用</button>' : ''}
          ${g.exists ? '<button type="button" class="btn danger sm" id="ugrant-del">收回额度</button>' : ''}
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="ugrant-save">保存</button>
        </div>
      </div>`;
  }

  return { build };
})();
