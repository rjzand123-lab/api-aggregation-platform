/* ============================================================
   个人中心 · 密钥管理 — 弹窗「修改密钥档位 / 反代」
   ------------------------------------------------------------
   本文件从 user-keys-dialogs.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        改档位 / 反代（保存走 key_tiers_update）
     -create.js    创建密钥
     -settings.js  密钥设置面板 + 消费封顶
     -models.js    可用模型列表
     主文件        window.UserKeysDialogs 汇总（对外接口不变）

   权限由后端二次校验：前端只负责按「可勾档位」渲染复选框，
   勾了超出等级的值也不会生效（后端拒绝）。
   依赖：KeyTiers、App.esc/modal/flash、Api.call、window.UserKeysCtx
   ============================================================ */
'use strict';

const UserKeysDialogTiers = (() => {

  /** 修改已有密钥的模型档位：复用 KeyTiers，保存走 key_tiers_update；权限由后端二次校验 */
  function openTiers(key) {
    const { me, loadKeys } = window.UserKeysCtx;
    const allowed = UserKeysDialogCreate.allowedMaskOf(me);
    const picked = Array.isArray(key.tiers) ? key.tiers : [];
    const extra = picked.filter(t => +t >= 3); // 历史专享档不在复选表里，保存时保留
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>修改密钥档位</h3>
        <p class="modal-sub">只改档位，密钥值不变，AI 工具无需重新配置。不能超出你的等级（${App.esc(KeyTiers.levelName(me.level))}）。</p>
        <form id="tiers-form">
          <label>模型档位（可多选）</label>
          <div id="tiers-box"></div>
          ${me.can_relay ? '<label class="tier-check" style="margin-top:2px;"><input type="checkbox" id="tiers-relay"> 反代渠道（可与档位并存）</label>' : ''}
          ${extra.length ? '<p class="modal-sub">该密钥含历史授权的专享档，保存时会保留。</p>' : ''}
          <label class="tier-check" style="margin-top:8px;"><input type="checkbox" id="tiers-lock"${+key.tier_locked ? ' checked' : ''}> 锁定此密钥的档位范围</label>
          <p class="modal-sub" style="margin-top:4px;">
            不勾选（默认）：这把密钥自动跟随你当前的等级与额外额度，管理员给你加额度后立即生效。<br>
            勾选：严格只允许上面勾选的档位，<b>之后新增的额度也不会自动开放</b>（适合「免费专用」这类固定用途的密钥）。
          </p>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`);
    const box = document.getElementById('tiers-box');
    KeyTiers.render(box, allowed, picked.length ? picked : [-1]);
    const relayEl = document.getElementById('tiers-relay');
    if (relayEl) relayEl.checked = +key.key_type === 6;
    const lockEl = document.getElementById('tiers-lock');
    document.getElementById('tiers-form').addEventListener('submit', async e => {
      e.preventDefault();
      // 去重：最高级用户勾了专享档时，extra 里也有 3，避免重复下发
      const tiers = [...new Set(KeyTiers.read(box).concat(extra))];
      const relay = relayEl ? (relayEl.checked ? 1 : 0) : (+key.key_type === 6 ? 1 : 0);
      if (!tiers.length && !relay) { App.flash('请至少选择一个模型档位', true); return; }
      try {
        // 后端读 id + key_tiers 掩码，并显式读 key_type 决定反代标记：
        //   勾选反代 → 传 6；取消勾选 → 传按掩码推导的普通类型。
        // （此前后端不读 key_type，取消反代永远不生效）
        await Api.call('/api/user.php?route=key_tiers_update', {
          method: 'POST',
          body: {
            id: key.id,
            key_tiers: KeyTiers.maskOf(tiers),
            key_type: relay ? 6 : KeyTiers.keyTypeOf(KeyTiers.maskOf(tiers)),
            // 档位锁定：1=严格按上面勾选（自我限制），0=跟随等级+额外额度
            tier_locked: lockEl && lockEl.checked ? 1 : 0,
          },
          csrf: true,
        });
        close(); App.flash('已更新密钥设置'); loadKeys();
      } catch (err) { /* Api 已提示 */ }
    });
  }

  return { openTiers };
})();
