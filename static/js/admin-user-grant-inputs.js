/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗的输入控件与消耗明细
   （admin-user-grant-inputs.js）

   从 admin-user-grant-actions.js 拆出（原文件 260 行，超 240 死线）。
   拆分依据是职责：动作层回答「点这个按钮调哪个接口」，
   本文件回答「这个数字输入框怎么读、这份额度被谁花掉了」——
   两件事互不依赖，混在一起只会让两边都读不完。

   依赖：common.js（App.esc）、api.js、admin-user-grant-util.js
   ============================================================ */
'use strict';

window.AdminUserGrantInputs = (() => {
  const { T, num } = window.AdminUserGrantUtil;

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
    el.innerHTML = '<table style="width:100%;font-size:var(--fs-1, 12px);">'
      + '<tr><th style="text-align:left;">密钥</th><th>请求</th><th>token</th><th>金额</th></tr>'
      + list.map(r => '<tr>'
        + '<td style="text-align:left;">' + T(r.key_name || ('#' + r.key_id)) + '</td>'
        + '<td style="text-align:right;">' + (+r.req_n || 0) + '</td>'
        + '<td style="text-align:right;">' + T(num(r.tokens)) + '</td>'
        + '<td style="text-align:right;">¥' + (+r.cost || 0).toFixed(4) + '</td>'
        + '</tr>').join('')
      + '</table>';
  }

  return { upgradeLimitInputs, readLimit, loadUsage };
})();
