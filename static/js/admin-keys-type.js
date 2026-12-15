/* ============================================================
   管理后台 · 客户端密钥 /「修改密钥类型」弹窗
   本文件从 admin-keys.js 拆出（原文件 330 行 > 200 行硬上限）。
   职责：渲染可勾档位并回显当前 tiers，保存只改档位，密钥值不变。
   用法：admin-keys-settings.js 的「密钥类型 → 修改」调 open(keyId, ctx)。
   依赖：App.modal / App.flash、Api.call、key-tiers.js、admin-keys-render.js

   2026-11-27 两个修正（需求：「新建密钥以及改已有密钥的权限等级不能改到最高」）：
   ① 档位不再按等级置灰——四个档位全可勾，超出等级的部分由跨档倍率
      （后端 crosstier.go：跨档统一 ×1.24）加价。
      与用户端 user-keys-dialogs-create.js 的 allowedMaskOf 口径统一。
   ② 反代勾选框已于 2026-12-12 删除：反代渠道并入最高档，
      能否调用由档位 bit3 决定，不再需要单独的勾选框。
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
    // 计费方式与自动顺序：与用户端 key_tiers_update 共用同一套口径
    const ORDER_NAMES = {
      paid: '购买的额度包',
      balance: '按量付费（按这把钥匙勾选的档位）',
      daily: '每天送的免费额度（只能用初级档）',
    };
    const ORDER_DEFAULT = ['paid', 'balance', 'daily'];
    const parseOrder = raw => {
      const known = String(raw || '').split(',').map(s => s.trim()).filter(s => ORDER_NAMES[s]);
      const uniq = Array.from(new Set(known));
      ORDER_DEFAULT.forEach(s => { if (!uniq.includes(s)) uniq.push(s); });
      return uniq.slice(0, 3);
    };
    let order = parseOrder(k.auto_order);
    let billMode = Number(k.billing_mode) || 0;
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>修改密钥类型</h3>
        <p class="modal-sub">只改档位与密钥设置，密钥值不变，工具无需重新配置。
          只能选一个档位；选高于所属用户等级（${App.esc(KeyTiers.levelName(level))}）的档位按跨档倍率加价。</p>
        <form id="type-form">
          <label>计费方式（决定这一笔从哪个口袋出钱）</label>
          <div class="bill-tabs" id="bill-tabs" role="tablist">
            <button type="button" class="bill-tab" data-mode="0" role="tab">自动</button>
            <button type="button" class="bill-tab" data-mode="1" role="tab">按量付费</button>
            <button type="button" class="bill-tab" data-mode="2" role="tab">只用额度包</button>
          </div>
          <label>模型档位</label>
          <div id="key-type-tier-box"></div>
          <label class="tier-check" style="margin-top:8px;"><input type="checkbox" id="type-lock"${+k.tier_locked ? ' checked' : ''}> 锁定此密钥的档位范围</label>
          <p class="modal-sub" style="margin-top:4px;">不勾选：跟随用户等级与额外额度自动开放；勾选：严格只允许上面勾选的档位。</p>
          <div id="exhaust-wrap">
            <label>自动模式的扣费顺序（从上往下依次尝试）</label>
            <div id="order-list" style="margin-top:8px;"></div>
            <p class="modal-sub" style="margin-top:6px;">排在前面的先用；某一段付不起时自动跳到下一段，全部付不起才会被拒绝。</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确定</button>
          </div>
        </form>
      </div>`);
    const box = document.getElementById('key-type-tier-box');
    // 空档位传哨兵 -1，避免组件把“未选中”误解为全选
    // 第 4 参：该密钥所属用户是否贡献者（决定「专享」显示为只读已勾）。
    // 优先用密钥行自带的 owner_contributor（逐行下发，不依赖 users 列表）；
    // 超级密钥（不绑定用户）没有归属，不显示专享。
    const ownerContrib = +k.owner_contributor === 1;
    KeyTiers.render(box, ALL_TIER_MASK, picked.length ? picked : [-1], ownerContrib);
    const billTabs = Array.from(document.querySelectorAll('#bill-tabs .bill-tab'));
    const exhaustWrap = document.getElementById('exhaust-wrap');
    const orderList = document.getElementById('order-list');
    const syncBill = () => {
      billTabs.forEach(btn => btn.classList.toggle('active', Number(btn.dataset.mode) === billMode));
      if (exhaustWrap) exhaustWrap.style.display = billMode === 0 ? '' : 'none';
    };
    billTabs.forEach(btn => btn.addEventListener('click', () => {
      billMode = Number(btn.dataset.mode) || 0;
      syncBill();
    }));
    syncBill();
    const renderOrder = () => {
      if (!orderList) return;
      orderList.innerHTML = order.map((stage, i) => `
        <div class="order-row">
          <span class="order-no">${i + 1}</span>
          <span class="order-name">${ORDER_NAMES[stage]}</span>
          <button type="button" class="order-mv" data-move="up" data-i="${i}"${i === 0 ? ' disabled' : ''}>↑</button>
          <button type="button" class="order-mv" data-move="down" data-i="${i}"${i === order.length - 1 ? ' disabled' : ''}>↓</button>
        </div>`).join('');
      orderList.querySelectorAll('.order-mv').forEach(btn => {
        btn.addEventListener('click', () => {
          const i = Number(btn.dataset.i);
          const j = btn.dataset.move === 'up' ? i - 1 : i + 1;
          if (j < 0 || j >= order.length) return;
          [order[i], order[j]] = [order[j], order[i]];
          renderOrder();
        });
      });
    };
    renderOrder();
    // 存量密钥里超出本次可勾范围的档位（旧数据）：复选表不展示，保存时原样保留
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
      if (!tiers.length) { App.flash('请选择一个模型档位', true); return; }
      try {
        // key_type 由后端按掩码推导（反代类型已退场）
        const lockEl = document.getElementById('type-lock');
        await Api.call('/api/admin?route=key_type_update', {
          method: 'POST',
          body: {
            id: keyId,
            key_tiers: KeyTiers.maskOf(tiers),
            tier_locked: lockEl && lockEl.checked ? 1 : 0,
            billing_mode: billMode,
            auto_order: order.join(','),
          },
          csrf: true,
        });
        App.flash('已修改');
        close();
        reload();
      } catch (err) { apiErr(err); }
    });
  }

  return { open };
})();
