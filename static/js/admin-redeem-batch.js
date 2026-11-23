/* ============================================================
   管理后台 · 充值卡密 / 批量选择与删除（admin-redeem-batch.js）
   职责：勾选、批量删除、单条删除的确认与调用。
   关联：admin-redeem.js（列表渲染与取数，本文件被它调用）
   依赖：common.js（App.confirmDialog / App.flash）、api.js

   删除语义（与后端 redeem_delete 一致）：
     · 未使用 → 真正删除记录（清理库存占用）
     · 已使用 → **只删记录，余额与流水不回退**
     · 已作废 → 同未使用

   为什么确认文案必须写明「已用不回退」：
      否则管理员会以为删除等于退款，删完发现用户余额没变会以为功能坏了；
      更糟的是他可能想靠删除来「收回」发错的额度，结果白删了记录。
   ============================================================ */
'use strict';

const RedeemBatch = (() => {
  /**
   * 执行删除（单条与批量共用）
   * @param {number[]} ids
   * @param {Array<{id:number,status:number}>} [meta] 有 meta 时用于统计已用数量
   * @param {Function} onDone 删除成功后回调（通常是重新 load）
   * @param {Function} apiErr 错误展示
   */
  function deleteCodes(ids, meta, onDone, apiErr) {
    const list = meta || ids.map(id => ({ id, status: -1 }));
    const used = list.filter(x => x.status === 1).length;
    const unused = list.length - used;
    let tip = '确认删除 ' + list.length + ' 条卡密记录？';
    if (used > 0) {
      tip += '\n\n其中 ' + used + ' 条【已使用】：只删除记录，用户余额与流水【不会回退】' +
        '（兑换时已记账，删除仅清理库存记录）。';
    }
    if (unused > 0) {
      tip += '\n其中 ' + unused + ' 条未使用/已作废：将被真正删除。';
    }
    App.confirmDialog(tip, () => {
      Api.call('/api/admin.php?route=redeem_delete', {
        method: 'POST', body: { ids }, csrf: true,
      }).then(r => {
        App.flash('已删除 ' + (r.deleted || list.length) + ' 条' +
          (r.used ? '（其中 ' + r.used + ' 条已使用，余额未回退）' : ''));
        onDone();
      }).catch(apiErr);
    });
  }

  /**
   * 绑定全选与「批量删除」按钮
   * @param {object} opts { onDone, apiErr }
   */
  function bind(opts) {
    const o = opts || {};
    const onDone = o.onDone || (() => {});
    const apiErr = o.apiErr || (e => App.flash(e.message, true));

    const checkAll = document.getElementById('rc-check-all');
    if (checkAll) {
      checkAll.addEventListener('change', () => {
        document.querySelectorAll('.rc-check').forEach(c => { c.checked = checkAll.checked; });
      });
    }

    const sel = () => Array.from(document.querySelectorAll('.rc-check:checked'))
      .map(c => ({ id: +c.dataset.id, status: +c.dataset.status }));

    // 批量按钮挂在筛选行右侧（不额外占标题行，保持界面简洁）
    const bar = document.querySelector('.row-actions');
    if (bar && !document.getElementById('rc-batch-del')) {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'btn sm danger';
      btn.id = 'rc-batch-del';
      btn.textContent = '批量删除';
      btn.addEventListener('click', () => {
        const picked = sel();
        if (!picked.length) { App.flash('请先勾选要删除的卡密', true); return; }
        deleteCodes(picked.map(x => x.id), picked, onDone, apiErr);
      });
      bar.appendChild(btn);
    }
  }

  return { bind, deleteCodes };
})();
