/* 密钥档位复选组件：管理端 / 用户端建密钥弹窗共用
 * 说明：公共档位只有 免费/中等/高级 三档（付费档与赞助专属源不进勾选，由等级/绑源决定）。
 * 用法：
 *   KeyTiers.render(container, allowedMask, selectedTiers)   // 渲染复选框，allowedMask 外的置灰
 *   KeyTiers.read(container)                                 // → [0,1,2]
 *   KeyTiers.describe(mask)                                  // → "免费+中等"
 *   KeyTiers.levelName(level) / KeyTiers.allowedMask(level)
 */
'use strict';
(function () {
  const LEVELS = ['初级', '中级', '高级', '赞助', '特权'];
  const TIERS = ['免费', '中等', '高级'];
  // 与 common/user-levels.php 的 user_level_defs() 保持一致
  const LEVEL_MASK = [1, 3, 7, 7, 15];

  function levelName(level) {
    return LEVELS[+level] || '未知';
  }

  function allowedMask(level) {
    return LEVEL_MASK[+level] || 1;
  }

  function render(el, allowed, selected) {
    if (!el) return;
    allowed = +allowed || 0;
    const picked = Array.isArray(selected) ? selected.map(Number) : [];
    el.innerHTML = TIERS.map((name, t) => {
      const ok = (allowed & (1 << t)) !== 0;
      const on = picked.indexOf(t) >= 0 || (!picked.length && ok);
      return '<label class="tier-check' + (ok ? '' : ' is-off') + '" style="display:inline-flex;align-items:center;gap:6px;margin:0 14px 8px 0;">' +
        '<input type="checkbox" value="' + t + '"' + (on && ok ? ' checked' : '') + (ok ? '' : ' disabled') + '> ' + name +
        '</label>';
    }).join('');
  }

  function read(el) {
    if (!el) return [];
    return Array.prototype.slice.call(el.querySelectorAll('input[type=checkbox]'))
      .filter(c => c.checked && !c.disabled)
      .map(c => +c.value);
  }

  function describe(mask) {
    const out = [];
    for (let t = 0; t < TIERS.length; t++) {
      if ((+mask & (1 << t)) !== 0) out.push(TIERS[t]);
    }
    return out.length ? out.join('+') : '未授权';
  }

  window.KeyTiers = { LEVELS, TIERS, levelName, allowedMask, render, read, describe };
})();
