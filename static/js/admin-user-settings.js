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

   本文件原 209 行，已按「表单构建 / 账号动作」拆分：
     · admin-user-settings-form.js    弹窗 HTML 构建
     · admin-user-settings-actions.js 等级 / 启停 / 重置密码
   本文件保留 open() 入口与跨模块入口（财务、额外额度、接入源）。
   对外接口保持不变：AdminUserSettings.open(u, opts)

   依赖：common.js、api.js、key-tiers.js、admin-user-billing.js、admin-user-sources.js
   ============================================================ */
'use strict';

const AdminUserSettings = (() => {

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

    const close = App.modal(AdminUserSettingsForm.build(u));

    // 等级 / 启停 / 重置密码
    AdminUserSettingsActions.bindAccount({ u, close, apiErr, onChanged });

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
    // 额度互转（2026-11-27）：赠送额 ↔ 充值额，总额不变、只改归属。
    // 独立入口而非塞进调整弹窗——调整会改总额，互转不会，混在一起最易误操作。
    const convertBtn = document.getElementById('uset-convert');
    if (convertBtn) {
      convertBtn.addEventListener('click', () => {
        if (needBilling()) billing.openConvert(u);
      });
    }
    document.getElementById('uset-logs').addEventListener('click', () => {
      if (needBilling()) billing.openLogs(u);
    });
    // 资金账本（2026-11-27）：只含资金事件、永不清理，排查「钱哪来的」用它，
    // 而不是被几百条模型调用淹没的「余额流水」。
    const auditBtn = document.getElementById('uset-audit');
    if (auditBtn) {
      auditBtn.addEventListener('click', () => {
        if (needBilling()) billing.openAudit(u);
      });
    }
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

    // ---- 绑定的上游账号（贡献归属，2026-11-27）----
    const bindBtn = document.getElementById('uset-bindings');
    if (bindBtn) bindBtn.addEventListener('click', () => {
      if (typeof AdminUserBinding !== 'undefined') AdminUserBinding.open(u);
      else App.flash('绑定管理模块未加载，请刷新页面（Ctrl+F5）后重试', true);
    });

    void (o.users);
  }

  return { open };
})();
