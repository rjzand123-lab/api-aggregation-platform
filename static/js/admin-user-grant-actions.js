/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗动作（多批次版）

   本文件从 admin-user-grant.js 拆出，原文件超 200 行硬上限。
   职责：弹窗内的提交动作——新增一份、改某一份、清零某份、收回某份/全部。
   输入控件（自动进位 token 框）与消耗明细在 admin-user-grant-inputs.js，
   批次列表渲染在 admin-user-grant-batches.js。

   2026-11-25 改造要点：
     旧版只有「保存」一个动作，本质是覆盖那一份。
     现在一个用户可有多份，因此拆成：
       user_grant_add    新增一份（追加，不动旧的）
       user_grant_save   改指定 batch_id
       user_grant_reset  清零（带 batch_id 清该份，不带清全部）
       user_grant_del    收回（带 batch_id 删该份，不带删全部）

   2026-12-03：新增/编辑都带上 kind（gift / paid）。
     编辑时也传，是为了让「发错类型」能就地纠正；后端对「未传 kind」
     的处理是保留原值，所以旧缓存页面不会把付费包悄悄降成赠送。

   依赖：common.js（App.esc/App.flash）、api.js、admin-user-grant-util.js、
         admin-user-grant-form.js、admin-user-grant-inputs.js
   ============================================================ */
'use strict';

// 显式挂 window：admin-user-grant.js 通过 window 侧访问本模块的 _d / _batches。
window.AdminUserGrantActions = (() => {
  const { upgradeLimitInputs, readLimit, loadUsage } = window.AdminUserGrantInputs;

  /** 收集某个前缀下的档位勾选（禁用的不算额外档位） */
  function collectMask(scopeSel) {
    const scope = document.querySelector(scopeSel);
    if (!scope) return 0;
    return Array.prototype.slice
      .call(scope.querySelectorAll('input[data-role=tier]'))
      .filter(c => c.checked && !c.disabled)
      .reduce((m, c) => m | (+c.value), 0);
  }

  /** 统一的接口调用 + 成功刷新 */
  async function call(route, body, apiErr, onDone, okMsg) {
    try {
      await Api.call('/api/admin?route=' + route, {
        method: 'POST', body, csrf: true,
      });
      if (okMsg) App.flash(okMsg);
      onDone();
    } catch (e) { apiErr(e); }
  }

  /** 读下拉框的值（元素缺失时给默认值，避免整个提交被 null 打断） */
  function selVal(id, dflt) {
    const el = document.getElementById(id);
    return el ? el.value : dflt;
  }

  /** 新增一份 */
  function bindAdd(u, apiErr, refresh) {
    const addBtn = document.getElementById('ugrant-add');
    if (!addBtn) return;
    addBtn.addEventListener('click', () => {
      const mask = collectMask('#ugrant-add-tiers');
      if (!mask) {
        App.flash('请至少勾选一个档位', true);
        return;
      }
      call('user_grant_add', {
        id: +u.id,
        tier_mask: mask,
        token_limit: readLimit('ugrant-add-limit'),
        deduct_mode: +document.getElementById('ugrant-add-mode').value,
        expire_days: +document.getElementById('ugrant-add-days').value || 0,
        // 赠送 / 付费：决定这份额度是否提升限速（见 app/rpmtier.go）
        kind: selVal('ugrant-add-kind', 'gift'),
        // 版本：决定峰时能不能用（写进备注，由后端合并）
        version: selVal('ugrant-add-version', '100'),
        remark: document.getElementById('ugrant-add-remark').value || '',
      }, apiErr, refresh, '已新增一份额度');
    });
  }

  /** 批次级动作（事件委托：批次列表是动态渲染的） */
  function bindBatchActions(p) {
    const { u, close, apiErr, refresh } = p;
    //
    // 委托根必须是**弹窗自身**（close.root），不能是 document（2026-11-25 修复）：
    // bind 每次打开弹窗都会执行一次，绑在 document 上就是「打开 N 次 → 叠加
    // N 个监听器」，而 close() 只 remove 遮罩、从不摘除 document 监听器。
    // 后果是一次点击触发 N 次处理（重复调接口、编辑区被连续 toggle 两次
    // 看起来像「点了没反应」）。绑在弹窗根节点上，随遮罩移除一起被回收。
    const root = (typeof close === 'function' && close.root) || document;
    root.addEventListener('click', (ev) => {
      const btn = ev.target.closest('[data-act]');
      if (!btn) return;
      const act = btn.dataset.act;
      const batchId = +btn.dataset.batch;
      if (!batchId) return;

      if (act === 'edit') {
        const holder = document.querySelector('[data-edit-for="' + batchId + '"]');
        if (!holder) return;
        if (holder.style.display !== 'none') { holder.style.display = 'none'; return; }
        // 需要原始的 batch 数据才能渲染编辑表单
        const raw = (AdminUserGrantActions._batches || []).find(b => +b.id === batchId);
        if (!raw) return;
        holder.innerHTML = AdminUserGrantForm.editForm(raw, AdminUserGrantActions._d || {});
        holder.style.display = 'block';
        // 编辑表单是动态插入的，插入后才能绑定进位控件
        upgradeLimitInputs();
        return;
      }
      if (act === 'edit-cancel') {
        const holder = document.querySelector('[data-edit-for="' + batchId + '"]');
        if (holder) { holder.innerHTML = ''; holder.style.display = 'none'; }
        return;
      }
      if (act === 'edit-save') {
        const mask = collectMask('#ugrant-edit-tiers-' + batchId);
        if (!mask) { App.flash('请至少勾选一个档位', true); return; }
        call('user_grant_save', {
          id: +u.id,
          batch_id: batchId,
          tier_mask: mask,
          token_limit: readLimit('ugrant-edit-limit-' + batchId),
          deduct_mode: +document.getElementById('ugrant-edit-mode-' + batchId).value,
          expire_days: +document.getElementById('ugrant-edit-days-' + batchId).value || 0,
          kind: selVal('ugrant-edit-kind-' + batchId, 'gift'),
          version: selVal('ugrant-edit-version-' + batchId, '100'),
        }, apiErr, refresh, '已保存这一份');
        return;
      }
      if (act === 'reset') {
        if (!confirm('把这一份的已用 token 清零（该份重新给满）？其它份不受影响。')) return;
        call('user_grant_reset', { id: +u.id, batch_id: batchId }, apiErr, refresh, '已清零这一份');
        return;
      }
      if (act === 'del') {
        if (!confirm('收回这一份？其它份不受影响。')) return;
        call('user_grant_del', { id: +u.id, batch_id: batchId }, apiErr, refresh, '已收回这一份');
        return;
      }
      if (act === 'resume') {
        // 恢复不动额度，只解除暂停并把输出基线抬到当前值。
        // 明确告诉管理员「额度没变」：他可能以为恢复会补回被扣的量。
        if (!confirm('恢复这一份额度？\n\n额度与有效期不会变动，只解除暂停。\n' +
          '输出计数从当前值重新开始累计，下次再超过 1% 会再次自动暂停。')) return;
        call('user_grant_resume', { id: +u.id, batch_id: batchId }, apiErr, refresh, '已恢复这一份');
      }
    });
  }

  /**
   * 绑定全部动作
   * @param {object} p {u, close, apiErr, onChanged, reopen}
   */
  function bind(p) {
    const { u, close, apiErr, onChanged, reopen } = p;
    // 弹窗已插入 DOM，把额度输入框升级成自动进位控件
    upgradeLimitInputs();
    // 批次列表的显示开关（显示具体额度包 / 隐藏已用完）。
    // 原始批次与档位掩码在渲染时挂到模块上（见 admin-user-grant.js），
    // 重绘列表时复用，避免为了一次勾选变化再请求一遍接口。
    window.AdminUserGrantBatches.bindFilters(
      () => AdminUserGrantActions._batches || [],
      () => +(AdminUserGrantActions._d || {}).base_mask || 0);
    // 动作后重开弹窗刷新数据（多批次改动会改变整个列表，重开最简单可靠）
    const refresh = () => { close(); reopen(); onChanged(); };

    bindAdd(u, apiErr, refresh);

    // ---- 收回全部 ----
    const delAll = document.getElementById('ugrant-del-all');
    if (delAll) {
      delAll.addEventListener('click', () => {
        if (!confirm('收回该用户的**全部**额外额度？所有批次立即失效。')) return;
        call('user_grant_del', { id: +u.id }, apiErr, refresh, '已收回全部额度');
      });
    }

    bindBatchActions({ u, close, apiErr, refresh });
  }

  return { bind, loadUsage, upgradeLimitInputs, readLimit };
})();
