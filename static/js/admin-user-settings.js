/* ============================================================
   管理后台 · 用户（users.html）· 「设置」弹窗

   2026-11-23 需求第 4 条：**操作列除删除外全部塞进设置**。
   本弹窗收纳原先散落在行内/财务页的全部单用户操作：
     等级（下拉，改完即时生效）
     启用 / 停用
     重置密码
     充值 / 赠送 / 扣减、余额流水、密钥消费封顶
     查看该用户接入的 API 源

   为什么做成一个弹窗而不是行内按钮组：
     一行里塞 5-6 个按钮后，窄屏会挤成多行、把「删除」这种危险操作顶到
     不显眼的位置；收进弹窗后每项都有完整说明文字，误点概率更低。

   依赖：common.js、api.js、key-tiers.js、admin-user-billing.js、admin-user-sources.js
   ============================================================ */
'use strict';

const AdminUserSettings = (() => {
  const T = App.esc;
  const money = (n, d = 4) => (+n || 0).toFixed(d);

  /** 等级下拉：文案取自 KeyTiers.LEVELS，不硬编码 */
  function levelOptions(level) {
    return KeyTiers.LEVELS.map((name, i) =>
      `<option value="${i}"${+level === i ? ' selected' : ''}>${T(name)}</option>`).join('');
  }

  /**
   * 打开设置弹窗。
   *
   * @param {object} u       用户行（来自 users 路由，含 balance/granted_balance 等）
   * @param {object} opts    { onChanged, apiErr, users }
   */
  function open(u, opts) {
    const o = opts || {};
    const apiErr = o.apiErr || (e => App.flash(e.message, true));
    const onChanged = o.onChanged || (() => {});

    const close = App.modal(`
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
      </div>`);

    // ---- 等级：改完立即保存并刷新列表 ----
    const lvSel = document.getElementById('uset-level');
    const lvTip = document.getElementById('uset-level-tip');
    lvSel.addEventListener('change', async () => {
      const level = +lvSel.value;
      try {
        await Api.call('/api/admin.php?route=user_set_level', {
          method: 'POST', body: { id: +u.id, level }, csrf: true,
        });
        if (lvTip) lvTip.textContent = '可勾档位：' + KeyTiers.describe(KeyTiers.allowedMask(level));
        App.flash('等级已更新为「' + KeyTiers.levelName(level) + '」');
        onChanged();
      } catch (e) {
        // 失败时把下拉还原成原值，避免界面显示成「改成功了」
        lvSel.value = String(+u.level);
        apiErr(e);
      }
    });

    // ---- 启停 ----
    document.getElementById('uset-toggle').addEventListener('click', async () => {
      // 后端 user_toggle 按传入 enabled 写库，缺字段时 boolToIntVal 返回 0（永远停用），
      // 必须按当前状态取反后显式下发，否则「启用」按钮永远点不动
      const next = +u.enabled ? 0 : 1;
      try {
        await Api.call('/api/admin.php?route=user_toggle', {
          method: 'POST', body: { id: +u.id, enabled: next }, csrf: true,
        });
        App.flash(next ? '已启用' : '已停用');
        close(); onChanged();
      } catch (e) { apiErr(e); }
    });

    // ---- 财务三项（弹窗叠弹窗：App.modal 支持多层，关闭后回到本弹窗）----
    const billing = typeof AdminUserBilling !== 'undefined' ? AdminUserBilling : null;
    const needBilling = id => {
      if (billing) return true;
      App.flash('财务模块未加载，请刷新页面（Ctrl+F5）后重试', true);
      void id;
      return false;
    };
    document.getElementById('uset-adjust').addEventListener('click', () => {
      if (needBilling()) billing.openAdjust(u);
    });
    // 扣减独立入口（2026-11-24）：原先只是调整弹窗下拉里的第三项，
    // 用户反馈「找不到扣减入口」。这里直接预选 reduce，但弹窗仍可切换操作。
    const reduceBtn = document.getElementById('uset-reduce');
    if (reduceBtn) {
      reduceBtn.addEventListener('click', () => {
        if (needBilling()) billing.openAdjust(u, 'reduce');
      });
    }
    document.getElementById('uset-logs').addEventListener('click', () => {
      if (needBilling()) billing.openLogs(u);
    });
    document.getElementById('uset-quota').addEventListener('click', () => {
      if (needBilling()) billing.openQuota(u);
    });

    // ---- 额外额度 ----
    // 列表行里带 grant_status 摘要（后端 users 路由已批量查好），
    // 这里只做「有没有」的一眼可见提示，详情进子弹窗
    const grantBadge = document.getElementById('uset-grant-badge');
    if (grantBadge) {
      if (u.grant_status && u.grant_status !== 'none') {
        grantBadge.textContent = '当前：' + (u.grant_status_name || u.grant_status)
          + (u.grant_tier_names ? '（' + u.grant_tier_names + '）' : '');
      } else {
        grantBadge.textContent = '当前：未设置';
      }
    }
    document.getElementById('uset-grant').addEventListener('click', () => {
      if (typeof AdminUserGrant !== 'undefined') {
        AdminUserGrant.open(u, { apiErr, onChanged });
      } else {
        App.flash('额外额度模块未加载，请刷新页面（Ctrl+F5）后重试', true);
      }
    });

    // ---- 接入源（只读）----
    document.getElementById('uset-sources').addEventListener('click', () => {
      if (typeof AdminUserSources !== 'undefined') AdminUserSources.open(u.id, apiErr);
      else App.flash('接入源模块未加载，请刷新页面后重试', true);
    });

    // ---- 重置密码 ----
    document.getElementById('uset-pass').addEventListener('submit', async e => {
      e.preventDefault();
      const pw = e.target.password.value;
      try {
        await Api.call('/api/admin.php?route=user_reset_pass', {
          method: 'POST', body: { id: +u.id, password: pw }, csrf: true,
        });
        e.target.password.value = '';
        App.flash('密码已重置');
      } catch (err) { apiErr(err); }
    });

    void (o.users);
  }

  return { open };
})();
