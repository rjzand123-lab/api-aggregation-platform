/* 密钥档位复选组件：管理端 / 用户端建密钥弹窗共用
 * 档位：初级 / 中级 / 高级 / 最高（**模型档位**，仍是四档，2026-12-04 未变）。
 *
 * ## 别把「用户等级」和「模型档位」搞混（2026-12-04）
 *
 *	用户等级（LEVELS）  免费 / 付费 两级 —— 决定限速与权限上限
 *	模型档位（TIERS）   初级/中级/高级/最高 四档 —— 标记模型成本高低
 *
 * 用户等级压成了两级，但模型档位**没有压**：它标记的是「这个源/模型
 * 贵不贵」，与用户身份无关。所以下面 LEVELS 变了、TIERS 没变。
 *
 * ## 跨档倍率已取消（2026-12-04）
 *
 * 旧注释写的「跨 1 档 ×1.3 / ×1.6 / ×2.0」已废弃（见后端 crosstier.go）。
 * 现在任何等级调任何档位都是原价；成本差异通过 price_rules 的源级
 * 单价体现，不再用倍率惩罚用户。四个档位仍全部可勾。
 *
 * 用法：
 *   KeyTiers.render(container, allowedMask, selectedTiers)   // 渲染复选框，allowedMask 外的置灰/隐藏
 *   KeyTiers.read(container)                                 // → [0,1,2,3]
 *   KeyTiers.describe(mask)                                  // → "初级+中级"
 *   KeyTiers.levelName(level) / KeyTiers.allowedMask(level)
 */
'use strict';
(function () {
  // 两级（2026-12-04）：免费 / 付费。
  // 后端对应 internal/app/levels.go 的 LevelName，两边必须逐位一致。
  const LEVELS = ['免费', '付费'];
  // 密钥档位名（2026-11-27 定稿为**五档**）：
  //   初级 / 中级 / 高级 / 最高 / 专享
  //
  // 「最高」= 反代渠道（后端 TierEffective 把 tier=4 折成 3），
  //   所以反代不再是独立勾选框，勾「最高」就能走反代渠道。
  //
  // 「专享」= 可调用**自己贡献的上游账号**。它由 users.is_contributor 派生
  //   （后端 auth_part2.go 自动叠加 bit4），**用户不能手动勾选/取消**：
  //   贡献还在就有，贡献没了自动消失。所以这里标 exclusive:true，
  //   render 时渲染成只读项。
  const TIERS = ['初级', '中级', '高级', '最高', '专享'];
  /** 可由用户勾选的档位下标（专享=4 不在内） */
  const EDITABLE = [0, 1, 2, 3];
  // 与后端 app.UserAllowedTierMask 一致（2026-12-08 四档）：
  //   0 初级 → 1（仅 bit0）
  //   1 中级 → 3（bit0-1）
  //   2 高级 → 7（bit0-2）
  //   3 最高 → 15（全档位，不再有跨档加价）
  //
  // 参数语义已从「用户等级」改成「可建密钥档位」（users.key_tier_level）。
  // 等级恒为一后，这个值决定用户能建多高的密钥，而密钥档位决定他
  // 调用时跨几档、要不要付 ×1.3 / ×1.6 / ×2.0。
  const LEVEL_MASK = [1, 3, 7, 15];

  /** 四个档位的完整掩码：建/改密钥时全部可勾 */
  const ALL_TIER_MASK = 15;

  function levelName(level) {
    return LEVELS[+level] || '未知';
  }

  function allowedMask(level) {
    return LEVEL_MASK[+level] || 1;
  }

  /** 该下标是否为「用户可勾选」的档位（专享不可勾） */
  function editable(t) {
    return EDITABLE.indexOf(+t) >= 0;
  }

  /**
   * 渲染档位**单选**（2026-12-04：密钥不再支持多档位）
   *
   * 需求原话：「现在我们的 API 密钥不支持多等级使用了，只支持单等级模式」。
   *
   * ## 为什么用 radio 而不是 checkbox
   *
   * 语义上就是互斥的：一把密钥只能属于一个档位。用 checkbox 表达互斥，
   * 用户能勾上两个，然后由后端悄悄取最高——他以为自己买了两档权限，
   * 实际只有一档。控件形态必须与规则一致，否则规则只能靠「解释」传达。
   *
   * ## 为什么保留 value 为掩码下标（0..3）而不是直接存掩码
   *
   * 与 read() / maskOf() 的既有契约一致：内部统一用「档位下标数组」，
   * 只在最终写入时转掩码。改这一层会让所有调用点都要跟着改。
   *
   * @param {HTMLElement} el      容器
   * @param {number} allowed      可勾选掩码（只含 bit0-3）
   * @param {number[]} selected   已选档位下标数组（单档位改造后最多一个）
   * @param {boolean} [exclusive] 该用户是否贡献者（true 时把「专享」渲染成只读项）
   */
  function render(el, allowed, selected, exclusive) {
    if (!el) return;
    allowed = +allowed || 0;
    const picked = Array.isArray(selected) ? selected.map(Number) : [];
    // 单选：取已选里的最高档作为默认选中（与后端 SingleTierMask 口径一致）。
    // 存量多档位密钥打开弹窗时，显示的就是它收敛后会变成的那一档，
    // 而不是「四个都没选」——后者会让用户以为密钥没配档位。
    const pickedMax = picked.filter(editable).length
      ? Math.max.apply(null, picked.filter(editable)) : -1;
    el.innerHTML = TIERS.map((name, t) => {
      // 专享：只读项。有贡献才显示（无贡献时不渲染，避免让人以为能选）
      if (!editable(t)) {
        if (!exclusive) return '';
        return '<label class="tier-check is-locked" title="贡献者自动获得，不可手动勾选" ' +
          'style="display:inline-flex;align-items:center;gap:6px;margin:0 14px 8px 0;opacity:.75;">' +
          '<input type="radio" checked disabled> ' + name +
          '<span style="font-size:var(--fs-1, 11px);opacity:.7;">（自动）</span></label>';
      }
      const ok = (allowed & (1 << t)) !== 0;
      // 既不允许、又不是历史已有档位：不渲染（避免普通用户看到灰框）
      if (!ok && picked.indexOf(t) < 0) return '';
      // 默认选中：优先用户已选中的最高档；都没选时取 allowed 里最高的可用档
      let on = pickedMax === t;
      if (pickedMax < 0 && ok) {
        for (let b = 3; b >= 0; b--) {
          if ((allowed & (1 << b)) !== 0) { on = (b === t); break; }
        }
      }
      return '<label class="tier-check' + (ok ? '' : ' is-off') + '" style="display:inline-flex;align-items:center;gap:6px;margin:0 14px 8px 0;">' +
        '<input type="radio" name="key-tier" value="' + t + '"' + (on && ok ? ' checked' : '') + (ok ? '' : ' disabled') + '> ' + name +
        '</label>';
    }).join('');
  }

  /** 读用户选中的档位（单选，返回 0 或 1 个元素；**不含专享**） */
  function read(el) {
    if (!el) return [];
    return Array.prototype.slice.call(el.querySelectorAll('input[type=radio]'))
      .filter(c => c.checked && !c.disabled && editable(c.value))
      .map(c => +c.value);
  }

  function describe(mask) {
    const out = [];
    for (let t = 0; t < TIERS.length; t++) {
      if ((+mask & (1 << t)) !== 0) out.push(TIERS[t]);
    }
    return out.length ? out.join('+') : '未授权';
  }

  /**
   * 档位数组 → 位掩码。后端 client_keys.key_tiers 存的是掩码。
   *
   * 只认 bit0-3：专享（4）是贡献者身份派生的只读项，**绝不写进 key_tiers**，
   * 否则贡献解除后库里会留下永久脏权限。
   */
  function maskOf(tiers) {
    if (!Array.isArray(tiers)) return 0;
    return tiers.reduce((m, t) => (editable(t) ? m | (1 << +t) : m), 0);
  }

  /** 位掩码 → 档位数组（列表回显用；含专享位时也会返回 4） */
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

  window.KeyTiers = { LEVELS, TIERS, EDITABLE, ALL_TIER_MASK, levelName, allowedMask, editable, render, read, describe, maskOf, listOf, keyTypeOf };
})();
