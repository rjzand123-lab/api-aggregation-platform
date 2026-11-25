/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗动作
   本文件从 admin-user-grant.js 拆出，原文件超 200 行硬上限。
   职责：弹窗内的提交动作——保存、清零已用、收回额度、加载消耗明细。
   依赖：common.js（App.esc/App.flash）、api.js、admin-user-grant-util.js
   ============================================================ */
'use strict';

const AdminUserGrantActions = (() => {
  const { T, num } = AdminUserGrantUtil;

  /**
   * 绑定全部动作
   * @param {object} p {u, close, apiErr, onChanged}
   */
  function bind(p) {
    const { u, close, apiErr, onChanged } = p;

    // ---- 保存 ----
    document.getElementById('ugrant-save').addEventListener('click', async () => {
      // 只收集「未禁用」的勾选项：禁用的（本来就有）不算额外档位，
      // 否则会把用户原有权限写进额外额度，导致额度用尽后也回不去
      // value 本身就是位值（1/2/4/8/16），直接按位或
      const mask = Array.prototype.slice
        .call(document.querySelectorAll('#ugrant-tiers input[type=checkbox]'))
        .filter(c => c.checked && !c.disabled)
        .reduce((m, c) => m | (+c.value), 0);
      if (!mask) {
        App.flash('请至少勾选一个「额外」档位（本来就有权限的档位不用勾）', true);
        return;
      }
      const body = {
        id: +u.id,
        tier_mask: mask,
        token_limit: +document.getElementById('ugrant-limit').value || 0,
        deduct_mode: +document.getElementById('ugrant-mode').value,
        expire_days: +document.getElementById('ugrant-days').value || 0,
      };
      try {
        await Api.call('/api/admin.php?route=user_grant_save', {
          method: 'POST', body, csrf: true,
        });
        App.flash('额外额度已保存');
        close(); onChanged();
      } catch (e) { apiErr(e); }
    });

    // ---- 清零已用 ----
    const resetBtn = document.getElementById('ugrant-reset');
    if (resetBtn) {
      resetBtn.addEventListener('click', async () => {
        if (!confirm('把已用 token 清零（额度重新给满）？')) return;
        try {
          await Api.call('/api/admin.php?route=user_grant_reset', {
            method: 'POST', body: { id: +u.id }, csrf: true,
          });
          App.flash('已清零');
          close(); onChanged();
        } catch (e) { apiErr(e); }
      });
    }

    // ---- 收回额度 ----
    const delBtn = document.getElementById('ugrant-del');
    if (delBtn) {
      delBtn.addEventListener('click', async () => {
        if (!confirm('彻底收回该用户的额外额度？此操作立即生效，该用户会回到原等级档位。')) return;
        try {
          await Api.call('/api/admin.php?route=user_grant_del', {
            method: 'POST', body: { id: +u.id }, csrf: true,
          });
          App.flash('已收回');
          close(); onChanged();
        } catch (e) { apiErr(e); }
      });
    }
  }

  /**
   * 消耗明细（异步加载，不阻塞弹窗打开）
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

  return { bind, loadUsage };
})();
