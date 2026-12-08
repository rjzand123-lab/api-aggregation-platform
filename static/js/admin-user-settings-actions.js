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

    // ---- 可建密钥档位：改完立即保存并刷新列表 ----
    //
    // 2026-12-08：写入目标从 users.level 改为 users.key_tier_level。
    // 路由名 user_set_level 保留（前端/审计/权限表都按它登记）。
    const lvSel = document.getElementById('uset-level');
    const lvTip = document.getElementById('uset-level-tip');
    lvSel.addEventListener('change', async () => {
      const level = +lvSel.value;
      try {
        await Api.call('/api/admin.php?route=user_set_level', {
          method: 'POST', body: { id: +u.id, level }, csrf: true,
        });
        // 档位决定「哪些档位是自带、不加价」，超出部分按跨档倍率加价。
        if (lvTip) lvTip.textContent = '自带档位：' + KeyTiers.describe(KeyTiers.allowedMask(level));
        App.flash('可建密钥档位已更新为「' + KeyTiers.levelName(level) + '」');
        onChanged();
      } catch (e) {
        // 失败时把下拉还原成原值，避免界面显示成「改成功了」
        lvSel.value = String(+u.key_tier_level);
        apiErr(e);
      }
    });

    // ---- 免限速开关：勾选/取消即保存 ----
    //
    // 为什么单独一个路由而不是并入 user_set_level：限速与等级是两个维度，
    // 运营号可能与普通用户同为「付费」等级，只有账号标记能区分它们。
    const unlim = document.getElementById('uset-rpm-unlimited');
    if (unlim) {
      unlim.addEventListener('change', async () => {
        const want = unlim.checked ? 1 : 0;
        try {
          await Api.call('/api/admin.php?route=user_set_rpm_unlimited', {
            method: 'POST', body: { id: +u.id, unlimited: want }, csrf: true,
          });
          App.flash(want ? '已开启免限速' : '已关闭免限速');
          onChanged();
        } catch (e) {
          // 失败还原勾选状态，避免界面显示成「改成功了」
          unlim.checked = !want;
          apiErr(e);
        }
      });
    }

    // ---- 反代渠道授权：多选框，勾选/取消即保存 ----
    //
    // 需求（2026-11-26）：管理员可以逐个渠道授权（只给 Trae、不给 WorkBuddy）。
    // 后端 user_set_relay_enabled 接收 relay_protocols 数组；空数组 = 关闭该能力
    // （后端会把 relay_enabled 一并置 0，避免「开关开着但白名单空」被解释成全部授权）。
    const protoBox = document.getElementById('uset-relay-proto-box');
    if (protoBox) {
      const saveProtos = async (nextBoxes) => {
        const protos = Array.prototype.slice
          .call(protoBox.querySelectorAll('.uset-relay-proto'))
          .filter(c => c.checked)
          .map(c => c.value);
        try {
          await Api.call('/api/admin.php?route=user_set_relay_enabled', {
            method: 'POST',
            body: { id: +u.id, enabled: protos.length ? 1 : 0, relay_protocols: protos },
            csrf: true,
          });
          App.flash(protos.length
            ? '已授权反代渠道：' + protos.join('、')
            : '已关闭该用户的反代渠道创建权限');
          onChanged();
        } catch (e) {
          // 失败时还原勾选状态，避免界面显示成「改成功了」
          if (nextBoxes) {
            protoBox.querySelectorAll('.uset-relay-proto').forEach(c => {
              c.checked = nextBoxes[c.value] === true;
            });
          }
          apiErr(e);
        }
      };
      // 记录改动前的状态，失败时用于还原
      protoBox.querySelectorAll('.uset-relay-proto').forEach(cb => {
        cb.addEventListener('change', () => {
          const snapshot = {};
          protoBox.querySelectorAll('.uset-relay-proto').forEach(c => {
            // 还原目标是「本次点击前的状态」：当前被点的那个取反
            snapshot[c.value] = c === cb ? !cb.checked : c.checked;
          });
          saveProtos(snapshot);
        });
      });
      const allBtn = document.getElementById('uset-relay-all');
      const noneBtn = document.getElementById('uset-relay-none');
      if (allBtn) allBtn.addEventListener('click', () => {
        protoBox.querySelectorAll('.uset-relay-proto').forEach(c => { c.checked = true; });
        saveProtos();
      });
      if (noneBtn) noneBtn.addEventListener('click', () => {
        protoBox.querySelectorAll('.uset-relay-proto').forEach(c => { c.checked = false; });
        saveProtos();
      });
    }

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
