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
          <label>计费方式（决定这一笔从哪个口袋出钱）</label>
          <div class="bill-tabs" id="bill-tabs" role="tablist">
            <button type="button" class="bill-tab" data-mode="0" role="tab">自动</button>
            <button type="button" class="bill-tab" data-mode="1" role="tab">按量付费</button>
            <button type="button" class="bill-tab" data-mode="2" role="tab">只用额度包</button>
          </div>
          <p class="modal-sub" id="bill-hint" style="margin-top:6px;"></p>
          <label>模型档位（可多选）</label>
          <div id="tiers-box"></div>
          <label class="tier-check" style="margin-top:2px;"><input type="checkbox" id="tiers-relay"> 反代渠道（等同最高档，可与档位并存）</label>
          ${extra.length ? '<p class="modal-sub">该密钥含历史授权的高档位，保存时会保留。</p>' : ''}
          <label class="tier-check" style="margin-top:8px;"><input type="checkbox" id="tiers-lock"${+key.tier_locked ? ' checked' : ''}> 锁定此密钥的档位范围</label>
          <p class="modal-sub" style="margin-top:4px;">
            不勾选（默认）：这把密钥自动跟随你当前的等级与额外额度，管理员给你加额度后立即生效。<br>
            勾选：严格只允许上面勾选的档位，<b>之后新增的额度也不会自动开放</b>（适合「免费专用」这类固定用途的密钥）。
          </p>
          <!-- 付费包用完后的去向（2026-12-08）：只在「自动」模式下有意义，单选 -->
          <div id="exhaust-wrap">
            <label>付费额度包用完之后</label>
            <label class="tier-check" style="margin-top:8px;"><input type="radio" name="free-daily" id="fd-use"${key.free_daily_fallback === 0 ? '' : ' checked'}> 继续用每天送的免费额度</label>
            <p class="modal-sub" style="margin-top:2px;">
              这段期间只能用<b>初级档</b>（免费额度只覆盖初级）；免费额度也用完就停，等第二天 0 点重置。
            </p>
            <label class="tier-check"><input type="radio" name="free-daily" id="fd-skip"${key.free_daily_fallback === 0 ? ' checked' : ''}> 直接按量付费</label>
            <p class="modal-sub" style="margin-top:2px;">
              不用免费额度，改为按上面勾选的档位从<b>余额</b>扣钱（跨档照倍率加价；余额为 0 会被拒绝）。
            </p>
          </div>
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
    const fdUseEl = document.getElementById('fd-use');
    const fdSkipEl = document.getElementById('fd-skip');

    // 计费方式（2026-12-08）：tab 决定从哪个口袋出钱，见 app/billmode.go
    //
    // 三档语义必须与后端一致，否则「用户以为选了按量付费、实际还在扣包」。
    // 「用完继续扣余额」只在「自动」下有意义：手动模式已经指定了口袋，
    // 那个开关再显示只会让人以为还能再兜一层。
    const BILL_HINTS = {
      0: '自动：有可用额度包就先走额度包；包用完了，按下面「用完继续扣余额」的开关决定停还是扣余额。',
      1: '按量付费：一律从余额扣钱，不看额度包。勾了哪一档就能调哪一档，超出你等级的部分按跨档倍率加价；余额为 0 会被拒绝。',
      2: '只用额度包：只从额度包出，绝不扣余额。包用完或过期就直接拒绝，需要你自己切回来。',
    };
    const billTabs = Array.from(document.querySelectorAll('#bill-tabs .bill-tab'));
    const billHint = document.getElementById('bill-hint');
    const exhaustWrap = document.getElementById('exhaust-wrap');
    let billMode = Number(key.billing_mode) || 0;
    const syncBill = () => {
      billTabs.forEach(btn => btn.classList.toggle('active', Number(btn.dataset.mode) === billMode));
      if (billHint) billHint.textContent = BILL_HINTS[billMode] || BILL_HINTS[0];
      // 「付费包用完后」的去向只在「自动」下有意义：手动模式已经指定了口袋
      if (exhaustWrap) exhaustWrap.style.display = billMode === 0 ? '' : 'none';
    };
    billTabs.forEach(btn => btn.addEventListener('click', () => {
      billMode = Number(btn.dataset.mode) || 0;
      syncBill();
    }));
    syncBill();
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
            // 计费方式：0=自动 1=按量付费 2=只用额度包（见 app/billmode.go）
            billing_mode: billMode,
            // 付费包用完后：1=继续用每日免费额度（默认） 0=直接按量付费
            //
            // 不再下发 grant_exhaust_action：它的语义（没有可用包时停还是扣钱）已被
            // 本开关覆盖，且缺省即保持原值，没必要再写一遍。
            free_daily_fallback: fdSkipEl && fdSkipEl.checked ? 0 : 1,
          },
          csrf: true,
        });
        close(); App.flash('已更新密钥设置'); loadKeys();
      } catch (err) { /* Api 已提示 */ }
    });
  }

  return { openTiers };
})();
