/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗动作（多批次版）

   本文件从 admin-user-grant.js 拆出，原文件超 200 行硬上限。
   职责：弹窗内的提交动作——新增一份、改某一份、清零某份、收回某份/全部、
         加载消耗明细。
   依赖：common.js（App.esc/App.flash）、api.js、admin-user-grant-util.js、
         admin-user-grant-form.js

   2026-11-25 改造要点：
     旧版只有「保存」一个动作，本质是覆盖那一份。
     现在一个用户可有多份，因此拆成：
       user_grant_add    新增一份（追加，不动旧的）
       user_grant_save   改指定 batch_id
       user_grant_reset  清零（带 batch_id 清该份，不带清全部）
       user_grant_del    收回（带 batch_id 删该份，不带删全部）
   ============================================================ */
'use strict';

const AdminUserGrantActions = (() => {
  const { T, num } = AdminUserGrantUtil;

  /** 收集某个前缀下的档位勾选（禁用的不算额外档位） */
  function collectMask(scopeSel) {
    const scope = document.querySelector(scopeSel);
    if (!scope) return 0;
    return Array.prototype.slice
      .call(scope.querySelectorAll('input[data-role=tier]'))
      .filter(c => c.checked && !c.disabled)
      .reduce((m, c) => m | (+c.value), 0);
  }

  /**
   * 把 token 额度输入框升级成「自动进位」控件（2026-11-25）
   *
   * 为什么要单独一步而不是在 HTML 里直接写：
   *   NumUnitInput 需要拿到 DOM 元素才能绑定事件，而弹窗 HTML 是
   *   字符串拼出来再插入的，插入前拿不到元素。
   *
   * 覆盖范围：新增表单的 #ugrant-add-limit 与各批次的
   *   #ugrant-edit-limit-<id>（编辑表单是点击时才生成的，所以
   *   每次展开编辑表单后也要调一次）。
   */
  function upgradeLimitInputs() {
    if (typeof NumUnitInput === 'undefined') return; // 脚本未加载时降级为普通输入
    document.querySelectorAll('input[data-unit-input="1"]').forEach(el => {
      if (el.dataset.unitBound === '1') return; // 已绑定过，避免重复绑事件
      // 精确值提示元素的 id 由 data-exact-for 指定（编辑表单每份一个，id 带批次号）
      const exactId = el.dataset.exactFor;
      NumUnitInput.bind(el, {
        initial: NumUnitInput.parse(el.value) || 0,
        min: 0,
        onExact: exactId ? (text) => {
          const box = document.getElementById(exactId);
          if (box) box.textContent = text;
        } : undefined,
      });
      el.dataset.unitBound = '1';
    });
  }

  /** 读某个输入框的真值（优先用控件记录的 raw，其次解析显示文本） */
  function readLimit(id) {
    const el = document.getElementById(id);
    if (!el) return 0;
    if (typeof el.getRawValue === 'function') return el.getRawValue();
    if (typeof NumUnitInput !== 'undefined') {
      const v = NumUnitInput.parse(el.value);
      return isNaN(v) ? 0 : v;
    }
    return +el.value || 0;
  }

  /** 统一的接口调用 + 成功刷新 */
  async function call(route, body, apiErr, onDone, okMsg) {
    try {
      await Api.call('/api/admin.php?route=' + route, {
        method: 'POST', body, csrf: true,
      });
      if (okMsg) App.flash(okMsg);
      onDone();
    } catch (e) { apiErr(e); }
  }

  /**
   * 绑定全部动作
   * @param {object} p {u, close, apiErr, onChanged, reopen}
   */
  function bind(p) {
    const { u, close, apiErr, onChanged, reopen } = p;
    // 弹窗已插入 DOM，把额度输入框升级成自动进位控件
    upgradeLimitInputs();
    // 动作后重开弹窗刷新数据（多批次改动会改变整个列表，重开最简单可靠）
    const refresh = () => { close(); reopen(); onChanged(); };

    // ---- 新增一份 ----
    const addBtn = document.getElementById('ugrant-add');
    if (addBtn) {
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
          remark: document.getElementById('ugrant-add-remark').value || '',
        }, apiErr, refresh, '已新增一份额度');
      });
    }

    // ---- 收回全部 ----
    const delAll = document.getElementById('ugrant-del-all');
    if (delAll) {
      delAll.addEventListener('click', () => {
        if (!confirm('收回该用户的**全部**额外额度？所有批次立即失效。')) return;
        call('user_grant_del', { id: +u.id }, apiErr, refresh, '已收回全部额度');
      });
    }

    // ---- 批次级动作（事件委托：批次列表是动态渲染的） ----
    document.addEventListener('click', async (ev) => {
      const btn = ev.target.closest('[data-act]');
      if (!btn) return;
      const act = btn.dataset.act;
      const batchId = +btn.dataset.batch;
      if (!batchId) return;

      // 展开编辑表单
      if (act === 'edit') {
        const holder = document.querySelector(`[data-edit-for="${batchId}"]`);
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
        const holder = document.querySelector(`[data-edit-for="${batchId}"]`);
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
      }
    });
  }

  /**
   * 消耗明细（异步加载，不阻塞弹窗打开）
   *
   * 只对「接口失败」兜底，渲染异常照常抛出给调试面板，
   * 否则明细表格渲染出错时用户只看到「明细加载失败」，真实原因被掩盖。
   * @param {object} u 用户行
   */
  async function loadUsage(u) {
    let usage = null;
    try {
      usage = await Api.call('/api/admin.php?route=user_grant_usage', {
        method: 'POST', body: { id: +u.id }, csrf: true,
      });
    } catch (e) {
      const el0 = document.getElementById('ugrant-usage');
      if (el0) el0.innerHTML = '<span class="muted">明细加载失败（不影响额度配置）</span>';
      return;
    }
    const list = (usage && usage.usage) || [];
    const el = document.getElementById('ugrant-usage');
    if (!el) return;
    if (!list.length) {
      el.innerHTML = '<span class="muted">近 30 天没有消费记录</span>';
      return;
    }
    el.innerHTML = '<table style="width:100%;font-size:13px;">'
      + '<tr><th style="text-align:left;">密钥</th><th>请求</th><th>token</th><th>金额</th></tr>'
      + list.map(r => `<tr>
          <td style="text-align:left;">${T(r.key_name || ('#' + r.key_id))}</td>
          <td style="text-align:right;">${+r.req_n || 0}</td>
          <td style="text-align:right;">${T(num(r.tokens))}</td>
          <td style="text-align:right;">¥${(+r.cost || 0).toFixed(4)}</td>
        </tr>`).join('')
      + '</table>';
  }

  return { bind, loadUsage, upgradeLimitInputs, readLimit };
})();
