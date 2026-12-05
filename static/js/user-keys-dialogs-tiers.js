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

  /** 修改已有密钥的模型档位：复用 KeyTiers，保存走 key_tiers_update */
  function openTiers(key) {
    const { me, loadKeys } = window.UserKeysCtx;
    // 四个档位全部可勾（2026-11-27）：不再按等级裁剪。
    //
    // 新口径是「超出等级的档位按跨档倍率加价」（后端 crosstier.go：
    // 跨 1 档 ×1.3 / 跨 2 档 ×1.6 / 跨 3 档 ×2.0），而不是「没权限不能勾」。
    // 反代渠道（tier=4）等同最高档，勾了「最高」即可调用。
    const allowed = KeyTiers.ALL_TIER_MASK;
    const picked = Array.isArray(key.tiers) ? key.tiers : [];
    // 超出 bit0-3 的历史档位（掩码里存在更高位）不展示，保存时原样保留。
    // 注意阈值是 >= 4：bit3（最高）现在是正常可勾档位，若按 >= 3 过滤，
    // 用户勾的「最高」会被当成历史遗留项重复处理。
    const extra = picked.filter(t => +t >= 4);
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>修改密钥档位</h3>
        <p class="modal-sub">只改档位，密钥值不变，AI 工具无需重新配置。
          四个档位都可勾；超出你等级（${App.esc(KeyTiers.levelName(me.level))}）的部分按跨档倍率加价
          （跨 1 档 ×1.3 / 跨 2 档 ×1.6 / 跨 3 档 ×2.0）。</p>
        <form id="tiers-form">
          <label>模型档位（可多选）</label>
          <div id="tiers-box"></div>
          <label class="tier-check" style="margin-top:2px;"><input type="checkbox" id="tiers-relay"> 反代渠道（等同最高档，可与档位并存）</label>
          ${extra.length ? '<p class="modal-sub">该密钥含历史授权的高档位，保存时会保留。</p>' : ''}
          <label class="tier-check" style="margin-top:8px;"><input type="checkbox" id="tiers-lock"${+key.tier_locked ? ' checked' : ''}> 锁定此密钥的档位范围</label>
          <p class="modal-sub" style="margin-top:4px;">
            不勾选（默认）：这把密钥自动跟随你当前的等级与额外额度，管理员给你加额度后立即生效。<br>
            勾选：严格只允许上面勾选的档位，<b>之后新增的额度也不会自动开放</b>（适合「免费专用」这类固定用途的密钥）。
          </p>
          <!-- 额度用尽后的行为（2026-12-05 方案 A） -->
          <label class="tier-check" style="margin-top:8px;"><input type="checkbox" id="tiers-exhaust"${+key.grant_exhaust_action ? ' checked' : ''}> 额度包用完后继续扣余额</label>
          <p class="modal-sub" style="margin-top:4px;">
            不勾选（默认）：<b>用完即停</b>。额度包用尽后直接拒绝请求，即使余额有钱也不会自动扣，第二天 0 点额度重置。<br>
            勾选：额度包用尽后自动切换为按量付费，从余额继续扣费（余额为 0 时仍会被拒绝）。
          </p>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`);
    const box = document.getElementById('tiers-box');
    KeyTiers.render(box, allowed, picked.length ? picked : [-1], !!me.is_contributor);
    const relayEl = document.getElementById('tiers-relay');
    if (relayEl) relayEl.checked = +key.key_type === 6;
    const lockEl = document.getElementById('tiers-lock');
    const exhaustEl = document.getElementById('tiers-exhaust');
    document.getElementById('tiers-form').addEventListener('submit', async e => {
      e.preventDefault();
      // 去重：extra 里是 bit4 以上的历史档位，正常不会与复选表重叠，
      // 但用 Set 兜一层，避免将来放宽范围时重复下发。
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
            // 额度用尽后：0=用完即停（默认），1=继续扣余额
            grant_exhaust_action: exhaustEl && exhaustEl.checked ? 1 : 0,
          },
          csrf: true,
        });
        close(); App.flash('已更新密钥设置'); loadKeys();
      } catch (err) { /* Api 已提示 */ }
    });
  }

  return { openTiers };
})();
