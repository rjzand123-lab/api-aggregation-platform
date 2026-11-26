/* 密钥档位复选组件：管理端 / 用户端建密钥弹窗共用
 * 档位：初级/中级/高级 对所有等级；专享档(付费)仅「最高」等级可见（公共付费源只对最高开放）。
 * 用法：
 *   KeyTiers.render(container, allowedMask, selectedTiers)   // 渲染复选框，allowedMask 外的置灰/隐藏
 *   KeyTiers.read(container)                                 // → [0,1,2,3]
 *   KeyTiers.describe(mask)                                  // → "初级+中级"
 *   KeyTiers.levelName(level) / KeyTiers.allowedMask(level)
 */
'use strict';
(function () {
  // 四级（2026-11-27 压缩）：原「赞助」是空档、「特权」改为贡献者 flag，
  // 后端对应 internal/app/levels.go 的 LevelName，两边必须逐位一致。
  const LEVELS = ['初级', '中级', '高级', '最高'];
  const TIERS = ['初级', '中级', '高级', '专享'];
  // 与后端 app.UserAllowedTierMask 一致：0→1 / 1→3 / 2→7 / 3→15（逐级递进）
  const LEVEL_MASK = [1, 3, 7, 15];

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
      const wasPicked = picked.indexOf(t) >= 0;
      // 既不允许、又不是历史已有档位：不渲染（避免普通用户看到「付费」灰框）
      if (!ok && !wasPicked) return '';
      const on = wasPicked || (!picked.length && ok);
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

  /** 档位数组 → 位掩码。后端 client_keys.key_tiers 存的是掩码，前端组件用的是数组，两边转换都走这里。 */
  function maskOf(tiers) {
    if (!Array.isArray(tiers)) return 0;
    return tiers.reduce((m, t) => (+t >= 0 && +t <= 3 ? m | (1 << +t) : m), 0);
  }

  /** 位掩码 → 档位数组（列表回显用；反代密钥的掩码 0 返回空数组） */
  function listOf(mask) {
    const out = [];
    for (let t = 0; t < TIERS.length; t++) {
      if ((+mask & (1 << t)) !== 0) out.push(t);
    }
    return out;
  }

  /**
   * 位掩码 → 兼容用 key_type（对齐后端 app.KeyTypeFromMask，见 internal/app/tiers.go）。
   * 前端改档位时必须一并下发 key_type：后端在 body 缺 key_type 时会「原为反代就保持反代」，
   * 只发掩码无法取消反代。
   */
  function keyTypeOf(mask) {
    switch (+mask) {
      case 1: return 0;
      case 2: return 1;
      case 4: return 2;
      case 7: return 3;
      case 8: return 4;
      case 15: return 5;
      default: return 3;
    }
  }

  window.KeyTiers = { LEVELS, TIERS, levelName, allowedMask, render, read, describe, maskOf, listOf, keyTypeOf };
})();
