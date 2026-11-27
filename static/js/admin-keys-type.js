/* ============================================================
   管理后台 · 客户端密钥 /「修改密钥类型」弹窗
   本文件从 admin-keys.js 拆出（原文件 330 行 > 200 行硬上限）。
   职责：渲染可勾档位并回显当前 tiers，保存只改档位/反代标记，密钥值不变。
   用法：admin-keys-settings.js 的「密钥类型 → 修改」调 open(keyId, ctx)。
   依赖：App.modal / App.flash、Api.call、key-tiers.js、admin-keys-render.js

   2026-11-27 两个修正（需求：「新建密钥以及改已有密钥的权限等级不能改到最高」）：
   ① 档位不再按等级置灰——四个档位全可勾，超出等级的部分由跨档倍率
      （后端 crosstier.go：跨 1 档 ×1.3 / 跨 2 档 ×1.6 / 跨 3 档 ×2.0）加价。
      与用户端 user-keys-dialogs-create.js 的 allowedMaskOf 口径统一。
   ② 反代勾选框的旧判断是 `level >= 4`，而等级已压缩成 0..3（最高=3），
      该条件永远为假——管理端从来没能勾上反代。改用 LevelMax=3。
   ============================================================ */
'use strict';

window.AdminKeysType = (() => {

  /** 四个模型档位的完整掩码（bit0-3）：全部可勾，见文件头① */
  const ALL_TIER_MASK = 15;
  /** 用户等级顶格值（3=最高），与后端 app.LevelMax 一致 */
  const LEVEL_MAX = 3;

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
    // 不绑定用户 = 超级密钥，视为顶格
    const level = bound ? (levels[k.user_id] ?? 0) : LEVEL_MAX;
    const picked = AdminKeysRender.tiersOf(k);
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>修改密钥类型</h3>
        <p class="modal-sub">只改档位，密钥值不变，工具无需重新配置。
          四个档位都可勾；超出所属用户等级（${App.esc(KeyTiers.levelName(level))}）的部分按跨档倍率加价。</p>
        <form id="type-form">
          <label>模型档位（可多选）</label>
          <div id="key-type-tier-box"></div>
          ${(level >= LEVEL_MAX || +k.key_type === 6) ? '<label class="tier-check" style="margin-top:2px;"><input type="checkbox" id="type-relay"> 反代渠道（可与档位并存）</label>' : ''}
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确定</button>
          </div>
        </form>
      </div>`);
    const box = document.getElementById('key-type-tier-box');
    const relayEl = document.getElementById('type-relay');
    if (relayEl) relayEl.checked = +k.key_type === 6;
    // 空档位（如纯反代密钥掩码为 0）传哨兵 -1，避免组件把“未选中”误解为全选
    // 第 4 参：该密钥所属用户是否贡献者（决定「专享」显示为只读已勾）。
    // 优先用密钥行自带的 owner_contributor（逐行下发，不依赖 users 列表）；
    // 超级密钥（不绑定用户）没有归属，不显示专享。
    const ownerContrib = +k.owner_contributor === 1;
    KeyTiers.render(box, ALL_TIER_MASK, picked.length ? picked : [-1], ownerContrib);
    // 存量密钥里超出本次可勾范围的档位（旧数据/纯反代）：复选表不展示，保存时原样保留
    const extraTiers = picked.filter(t => +t >= 4);
    if (extraTiers.length) {
      const tip = document.createElement('p');
      tip.className = 'modal-sub';
      tip.textContent = '该密钥含历史授权的高档位，保存时会保留、不会自动收回。';
      box.parentNode.insertBefore(tip, box.nextSibling);
    }
    document.getElementById('type-form').addEventListener('submit', async e => {
      e.preventDefault();
      const tiers = [...new Set(KeyTiers.read(box).concat(extraTiers))];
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
