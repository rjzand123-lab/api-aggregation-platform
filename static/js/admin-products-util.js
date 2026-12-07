/* ============================================================
   管理后台 · 商品 · 共享工具（admin-products-util.js）

   为什么单独成文件：商品页有「列表渲染」「新建/编辑弹窗」「补货弹窗」
   三个模块，它们都要用同一套类型定义与金额换算。放在任一模块里，
   另外两个就得跨模块取私有值（或在页面里挂隐式全局），
   一旦加载顺序变化就是静默 undefined。

   依赖：common.js（App.esc）
   ============================================================ */
'use strict';

window.AdminProductsUtil = (() => {
  const T = App.esc;

  // 商品类型：值与后端 products.kind 逐字一致（见 docs/商品系统设计.md）。
  // 三种类型的发货逻辑完全不同，所以下拉下面必须写出差异——
  // 否则管理员只能靠猜「档位包和额度包到底差在哪」。
  const KINDS = [
    { v: 'tier', name: '档位包', tip: '发货时：插一条付费额度包 + 把用户等级提升到包内档位' },
    { v: 'quota', name: '额度包', tip: '发货时：只插一条付费额度包，不改用户等级' },
    { v: 'topup', name: '充值', tip: '发货时：余额增加「售价」等额的钱，不含额度也不改等级' },
  ];

  // 档位勾选：bit0-3，与后端 app.GrantMaskAll 的取值对齐。
  // 只有 tier / quota 用得到，topup 必须为 0（否则会白送档位）。
  const TIER_BITS = [
    { name: '初级', bit: 1 },
    { name: '中级', bit: 2 },
    { name: '高级', bit: 4 },
    { name: '最高', bit: 8 },
  ];

  /** 类型值 → 中文名；未知值原样回显，便于发现后端加了新类型 */
  function kindName(k) {
    const hit = KINDS.find(x => x.v === k);
    return hit ? hit.name : String(k || '—');
  }

  /** 类型徽标（充值/额度包/档位包用不同颜色，一眼分出三类商品） */
  function kindBadge(k) {
    const cls = k === 'tier' ? 'on' : k === 'quota' ? 'mid' : 'warn';
    return '<span class="badge ' + cls + '">' + T(kindName(k)) + '</span>';
  }

  /**
   * 元 → 分。
   *
   * 必须先四舍五入再取整：0.29 * 100 在 IEEE754 下是 28.999999999999996，
   * 直接取整会变成 28 分 —— 每次保存少一分钱，金额越小错得越多。
   */
  function yuanToFen(v) {
    const n = Number(v);
    if (!Number.isFinite(n) || n < 0) return 0;
    return Math.round(n * 100);
  }

  /** 分 → 元（展示用，两位小数） */
  function fenToYuan(fen) {
    return ((+fen || 0) / 100).toFixed(2);
  }

  /** 分 → 带 ¥ 的展示串 */
  function priceText(fen) {
    return '¥' + fenToYuan(fen);
  }

  /** 档位复选框；prefix 区分不同表单，避免两个弹窗同时存在时选择器串到对方 */
  function tierBoxes(mask, prefix) {
    return TIER_BITS.map(t =>
      '<label class="tier-check" style="display:inline-flex;align-items:center;gap:6px;margin:0 14px 8px 0;">' +
      '<input type="checkbox" data-role="tier" data-prefix="' + prefix + '" value="' + t.bit + '"' +
      ((+mask & t.bit) ? ' checked' : '') + '> ' + t.name + '</label>').join('');
  }

  /** 收集某前缀下已勾选的档位掩码 */
  function readMask(prefix) {
    return Array.prototype.slice
      .call(document.querySelectorAll('input[data-role="tier"][data-prefix="' + prefix + '"]'))
      .filter(c => c.checked)
      .reduce((m, c) => m | (+c.value), 0);
  }

  /** 掩码 → 档位中文名串（列表里显示「高级+最高」比 12 好读得多） */
  function maskText(mask) {
    const out = TIER_BITS.filter(t => (+mask & t.bit) !== 0).map(t => t.name);
    return out.length ? out.join('+') : '—';
  }

  /**
   * 分项额度三项的输入框（2026-12-06）
   *
   * 抽到 util 而不是留在 form.js：那边已经 200+ 行，三段重复结构的输入框
   * 是纯样板。三项全 0 = 历史商品（发货只写单列 token_limit），
   * 三项都填才走分项扣减，所以提示文案必须把这条讲清楚——
   * 管理员填了两项就保存，会得到一个三项不完整的包。
   */
  function partsFields(d) {
    const v = n => +n || 0;
    const one = (name, label, val) =>
      '<div class="ff"><input type="number" name="' + name + '" min="0" step="1"'
      + ' value="' + v(val) + '" placeholder=" ">'
      + '<label>' + label + '</label></div>';
    return '<label style="margin-top:10px;">分项额度（<b>已停用</b>，留空即可）</label>'
      + one('tokens_hit', '缓存命中输入额度', d.tokens_hit)
      + one('tokens_miss', '缓存未命中输入额度', d.tokens_miss)
      + one('tokens_out', '输出额度', d.tokens_out)
      + '<p class="ff-hint"><b>新建商品请全部留空</b>：2026-12-07 起包改为'
      + '单一合计池，只按上面的 token 总额度扣，合计扣完才停。'
      + '三项填了会走已停用的分项扣减（任一项用完即停），'
      + '会让重度缓存用户「还有额度却不能用」。'
      + '此处仅用于修正改造前遗留的分项商品。</p>';
  }

  /** token 数量按「万/亿」压缩，避免 44205987 这种长串占满表格一列 */
  function tok(n) {
    n = Number(n) || 0;
    if (n <= 0) return '不限量';
    if (n >= 1e8) return (n / 1e8).toFixed(2) + ' 亿';
    if (n >= 1e4) return (n / 1e4).toFixed(1) + ' 万';
    return String(n);
  }

  /** 表单字段取值（不用 form.name 这类写法：控件的 name 会遮蔽表单自身属性）。
      管理端商品页的「表单」与「拆三项计算」两块都要按 name 取控件，
      2026-12-07 重复代码自查时收在这里（原来各写一份逐字相同的实现）。 */
  function fld(name) {
    return document.querySelector('#prod-form [name="' + name + '"]');
  }

  return {
    T, KINDS, TIER_BITS, kindName, kindBadge, fld,
    yuanToFen, fenToYuan, priceText,
    tierBoxes, readMask, maskText, tok, partsFields,
  };
})();
