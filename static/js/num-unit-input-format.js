/* ============================================================
   管理后台 · 自动进位数字输入框 · 数值格式化与解析（纯函数）
   职责：整数 ↔ 带中文单位的可读文本互转，以及千分位分组。
        只有数字/字符串运算，不碰 DOM，可脱离浏览器单独验证。
   关联：从 num-unit-input.js 拆出（原文件 292 行超死线，按职责拆三份）。
        本文件被 num-unit-input.js 组装成全局 NumUnitInput 的
        format / parse / group；输入框事件绑定见 num-unit-input-bind.js。
        单位取舍理由、「数字缓冲」设计说明保留在 num-unit-input.js 文件头。
   ============================================================ */
'use strict';

const NumUnitFormat = (() => {
  // 单位表：从大到小匹配，pow 是 10 的幂次
  const UNITS = [
    { suffix: '亿', pow: 8 },
    { suffix: '万', pow: 4 },
    { suffix: '千', pow: 3 },
  ];

  /**
   * 整数 → 带单位的可读文本
   *
   * 规则（「能进位就进位，尽量用大单位」）：
   *   10000    → 1万       （整除，最理想）
   *   15000    → 1.5万     （1 位小数）
   *   1234567  → 123.46万  （2 位小数，进位到万）
   *   1234     → 1234      （千位只在整除时用，"1千" 表示 1234 会误导）
   *
   * 为什么要容忍小数：token 额度本来就是估算量，用户填 1234567
   * 和看到 123.46万 在实际使用上没有区别，但后者一眼能看出量级。
   * 精确到个位的需求由输入框下方的「精确值」提示保证。
   *
   * @param {number} n 非负整数
   * @returns {string} 如 "1万" / "1.5万" / "123.46万" / "1234"
   */
  function format(n) {
    n = Math.floor(+n || 0);
    if (n < 0) return '0';
    if (n === 0) return '0'; // 0 = 不限量，有特殊含义，不套单位
    for (const u of UNITS) {
      const base = Math.pow(10, u.pow);
      if (n < base) continue;
      const v = n / base;
      // 千：只允许整除（"1.5千"不如"1500"直观，"1千"表示 1234 更是误导）
      // 万/亿：允许 2 位小数（1234567 → 123.46万，量级一眼可见）
      if (u.pow < 4) {
        if (n % base !== 0) continue;
        return String(v) + u.suffix;
      }
      const rounded = Math.round(v * 100) / 100;
      return String(rounded) + u.suffix;
    }
    return String(n);
  }

  /**
   * 文本 → 整数（支持中文单位与小数点）
   *
   * 可解析：
   *   "1000000" → 1000000
   *   "1万"     → 10000
   *   "1.5万"   → 15000
   *   "100万"   → 1000000
   *   "2千"     → 2000
   *   ""        → 0
   *   非法输入   → NaN（调用方据此保留原值）
   *
   * @param {string} s
   * @returns {number} 整数，或 NaN
   */
  function parse(s) {
    if (s === null || s === undefined) return NaN;
    let t = String(s).trim().replace(/[,，\s]/g, ''); // 去掉千分位与空格
    if (t === '') return 0;
    // 找出末尾的中文单位（只认一个）
    let mult = 1;
    for (const u of UNITS) {
      if (t.endsWith(u.suffix)) {
        mult = Math.pow(10, u.pow);
        t = t.slice(0, -u.suffix.length);
        break;
      }
    }
    if (t === '') return NaN;
    // 允许 "1.5" 这类小数；不允许其它非数字
    if (!/^\d+(\.\d+)?$/.test(t)) return NaN;
    const v = parseFloat(t) * mult;
    if (!isFinite(v)) return NaN;
    return Math.round(v);
  }

  /** 千分位（用于「精确值」提示，长数字一眼可数） */
  function group(n) {
    return String(Math.floor(+n || 0)).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  }

  return { format, parse, group };
})();

// 供 Node 环境单测使用（浏览器里 module 不存在，走上面的全局变量）
if (typeof module !== 'undefined' && module.exports) {
  module.exports = NumUnitFormat;
}
