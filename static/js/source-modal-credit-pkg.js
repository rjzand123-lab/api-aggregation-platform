/* ============================================================
   反代渠道编辑弹窗 · 额度包显示开关（渠道级查看偏好）
   ------------------------------------------------------------
   需求（2026-11-26）：
     ① 是否显示额度包（默认开）
     ② 是否隐藏已用完的额度包（默认开；**必须先开①才可选**，关①时置灰禁用）

   为什么是渠道级：这是「查看偏好」而不是数据。同一渠道下各账号的额度包
   结构由上游决定，逐账号配一遍是重复劳动；管理员想的是「这个渠道的包
   我要不要看、要不要看用完的」。

   存储：api_sources.credits_pkg_show / credits_pkg_hide_used（tinyint 0/1），
   由 source-modal-relayentry-submit.js 随表单提交，后端缺键时不写。

   本模块职责：
     · 渲染第 3 节标题下的两个开关（由 source-modal-relayentry-frag2.js 调用）
     · 维护「①关 → ②禁用」的联动
     · 给账号行提供 filterPackages()：按当前两个开关过滤套餐数组
   依赖：无（纯函数 + DOM）。使用方：source-modal-relayentry-frag2.js、
        source-modal-account-info-sync.js。
   ============================================================ */
'use strict';

const SourceModalCreditPkg = (() => {

  /** 当前偏好（弹窗打开时按源的实际值初始化，默认都开） */
  const state = { show: true, hideUsed: true };

  /** 套餐是否已用完：剩余 <= 0。remain 缺失时按「未用完」处理，不误隐藏 */
  function isUsedUp(p) {
    const n = Number((p || {}).remain);
    return Number.isFinite(n) && n <= 0;
  }

  /** 按当前开关过滤套餐数组（不修改入参） */
  function filterPackages(list) {
    const pkgs = Array.isArray(list) ? list : [];
    if (!state.show) return [];
    if (!state.hideUsed) return pkgs;
    return pkgs.filter(p => !isUsedUp(p));
  }

  /**
   * 第 3 节标题下的开关行 HTML。
   *
   * 两个都是开关（ui-components 规范：开=绿、关=灰），而不是复选框：
   * 它们控制的是「持续生效的显示偏好」，开关的形态更能表达「当前状态」。
   */
  function html(src) {
    const show = src ? +src.credits_pkg_show !== 0 : true;
    const hideUsed = src ? +src.credits_pkg_hide_used !== 0 : true;
    return `
        <div class="pkg-switches">
          <label class="sw" title="上游返回额度包明细时，在账号行里逐条列出">
            <input type="checkbox" id="pkg-show" name="credits_pkg_show" ${show ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">显示额度包</span>
          </label>
          <label class="sw" id="pkg-hide-used-wrap" title="只列出还有剩余的额度包；用完的只是噪音">
            <input type="checkbox" id="pkg-hide-used" name="credits_pkg_hide_used" ${hideUsed ? 'checked' : ''} ${show ? '' : 'disabled'}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">隐藏已用完</span>
          </label>
          <span class="sw-note" id="pkg-switch-note"></span>
        </div>`;
  }

  /** 读源的实际值到 state（弹窗打开时调用；新增渠道一律默认开） */
  function init(src) {
    state.show = src ? +src.credits_pkg_show !== 0 : true;
    state.hideUsed = src ? +src.credits_pkg_hide_used !== 0 : true;
  }

  /**
   * 绑定联动：①关掉时②置灰禁用（值保留，重新打开①即恢复原选择）。
   *
   * 为什么不把②的勾选也清掉：管理员可能只是临时不想看包，回头打开①时
   * 还希望「隐藏已用完」仍是上次的选择；清掉会让他每次都要重设。
   * 禁用而非隐藏：保留位置，避免两个开关一开一关时版面跳动。
   */
  function bind(onChange) {
    const showEl = document.getElementById('pkg-show');
    const hideEl = document.getElementById('pkg-hide-used');
    if (!showEl || !hideEl) return;
    const note = document.getElementById('pkg-switch-note');

    const syncDisabled = () => {
      hideEl.disabled = !showEl.checked;
      const wrap = document.getElementById('pkg-hide-used-wrap');
      if (wrap) wrap.style.opacity = showEl.checked ? '' : '.55';
      if (note) {
        note.textContent = showEl.checked
          ? (hideEl.checked ? '只列出还有剩余的包' : '列出全部包（含已用完）')
          : '已关闭额度包明细，账号行只显示剩余积分';
      }
    };

    const apply = () => {
      state.show = !!showEl.checked;
      state.hideUsed = !!hideEl.checked;
      syncDisabled();
      if (typeof onChange === 'function') onChange();
    };

    showEl.addEventListener('change', apply);
    hideEl.addEventListener('change', apply);
    syncDisabled();
  }

  return { html, bind, init, filterPackages, isUsedUp, state };
})();
