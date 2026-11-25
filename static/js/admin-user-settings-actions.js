/* ============================================================
   管理后台 · 用户 · 「设置」弹窗里的账号类动作
   本文件从 admin-user-settings.js 拆出，原文件超 200 行硬上限。
   职责：等级修改、启用/停用、重置密码——直接打 admin.php 的三个动作。
         资金 / 额外额度 / 接入源等跨模块入口留在 admin-user-settings.js。
   依赖：common.js（App.flash）、api.js、key-tiers.js
   ============================================================ */
'use strict';

const AdminUserSettingsActions = (() => {

  /**
   * 绑定账号类动作
   * @param {object} p {u, close, apiErr, onChanged}
   */
  function bindAccount(p) {
    const { u, close, apiErr, onChanged } = p;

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
  }

  return { bindAccount };
})();
