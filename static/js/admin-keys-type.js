/* ============================================================
   管理后台 · 客户端密钥 /「修改密钥类型」弹窗
   本文件从 admin-keys.js 拆出（原文件 330 行 > 200 行硬上限）。
   职责：按密钥所属用户 level 渲染可勾档位并回显当前 tiers，
        保存只改档位/反代标记，密钥值不变。
   用法：admin-keys-settings.js 的「密钥类型 → 修改」调 open(keyId, ctx)。
   依赖：App.modal / App.flash、Api.call、key-tiers.js、admin-keys-render.js
   ============================================================ */
'use strict';

window.AdminKeysType = (() => {

  /**
   * @param {number} keyId
   * @param {{getKey:Function, levelOf:Function, reload:Function, apiErr:Function}} ctx
   *        getKey 返回该密钥最新对象；levelOf 返回 { user_id: level } 映射
   */
  function open(keyId, ctx) {
    const { getKey, levelOf, reload, apiErr } = ctx;
    const k = getKey();
    const levels = levelOf();
    const bound = k.user_id !== null && k.user_id !== undefined;
    const level = bound ? (levels[k.user_id] ?? 0) : 4;
    const picked = AdminKeysRender.tiersOf(k);
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>修改密钥类型</h3>
        <p class="modal-sub">只改档位，密钥值不变，工具无需重新配置。</p>
        <form id="type-form">
          <label>模型档位（可多选）</label>
          <div id="key-type-tier-box"></div>
          ${(level >= 4 || +k.key_type === 6) ? '<label class="tier-check" style="margin-top:2px;"><input type="checkbox" id="type-relay"> 反代渠道（可与档位并存）</label>' : ''}
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确定</button>
          </div>
        </form>
      </div>`);
    const box = document.getElementById('key-type-tier-box');
    const relayEl = document.getElementById('type-relay');
    if (relayEl) relayEl.checked = +k.key_type === 6;
    // 空档位（最高/专享）传哨兵 -1，避免组件把“未选中”误解为全选
    KeyTiers.render(box, KeyTiers.allowedMask(level), picked.length ? picked : [-1]);
    // 历史授权里超出当前等级的档位（如旧全权限密钥的专享档）：复选表不展示，保存时原样保留
    const extraTiers = picked.filter(t => t >= 3);
    if (extraTiers.length) {
      const tip = document.createElement('p');
      tip.className = 'modal-sub';
      tip.textContent = '该密钥含历史授权的专享档，保存时会保留、不会自动收回。';
      box.parentNode.insertBefore(tip, box.nextSibling);
    }
    document.getElementById('type-form').addEventListener('submit', async e => {
      e.preventDefault();
      const tiers = KeyTiers.read(box).concat(extraTiers);
      const relay = relayEl ? (relayEl.checked ? 1 : 0) : (+k.key_type === 6 ? 1 : 0);
      if (!tiers.length && !relay) { App.flash('请至少选择一个模型档位', true); return; }
      try {
        await Api.call('/api/admin.php?route=key_type_update', { method: 'POST', body: { id: keyId, key_tiers: KeyTiers.maskOf(tiers), key_type: relay ? 6 : KeyTiers.keyTypeOf(KeyTiers.maskOf(tiers)) }, csrf: true });
        App.flash('已修改');
        close();
        reload();
      } catch (err) { apiErr(err); }
    });
  }

  return { open };
})();
