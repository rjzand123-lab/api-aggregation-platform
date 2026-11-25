/* ============================================================
   管理后台 · 自动进位数字输入框（token 额度专用）

   需求（2026-11-25）：
     token 数量太大，手输要数零，容易多写/少写一个零。
     希望**边输入边自动进位**：
       打 1 0 0 0     → 依次显示 1 → 10 → 100 → 1千
       再打 0         → 1万
       再打 0         → 10万
       退格           → 1万 → 1千 → 100 …
     提交给后端的仍然是**原始整数**，绝不能把 "1万" 发过去。

   为什么用「数字缓冲」而不是直接解析输入框文本：
     输入框显示 "1万" 之后，用户再打一个 0，文本会变成 "1万0"，
     从文本反推数字是歧义的（100000？还是 10000 后面跟个 0？）。
     因此必须单独维护一个「用户依次按下的数字串」digitBuf，
     显示永远是 format(parse(digitBuf))，这样追加/退格都能精确还原。

   交互设计：
     ① 数字键 / 退格 / 删除 走 keydown 拦截，完全由本控件控制
        （光标始终在末尾——因为值是按顺序追加的，中间插入没有意义）
     ② 其它输入（粘贴 "1.5万"、输入小数点等）走 input 事件宽松解析
     ③ 输入框下方可实时显示「= 精确值」，避免看到 12.35万 却不知道确切数字
     ④ 0 有特殊含义（= 不限量），显示为 "0" 而不是 "0千"

   依赖：无（纯原生，不依赖 common.js，便于 Node 单测）
   ============================================================ */
'use strict';

const NumUnitInput = (() => {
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

  /**
   * 绑定到一个输入框
   *
   * @param {HTMLInputElement} el
   * @param {object} opts
   *   opts.initial  初始值（整数）
   *   opts.min      最小值（默认 0）
   *   opts.max      最大值（可选）
   *   opts.onChange 值变化回调，收到 (raw, exactText)
   *   opts.onExact  仅「精确值文本」变化时回调（用于更新提示行）
   */
  function bind(el, opts) {
    const o = opts || {};
    const min = o.min === undefined ? 0 : o.min;
    const max = o.max;
    let raw = clamp(Math.floor(+o.initial || 0));
    // 数字缓冲：用户依次按下的数字串，是「显示」的唯一来源
    let digitBuf = String(raw);
    // 是否处于「自由输入」模式（用户输入了带单位/小数的内容）
    let freeText = '';

    function clamp(n) {
      if (n < min) n = min;
      if (max !== undefined && n > max) n = max;
      return n;
    }

    /** 把当前值渲染到输入框（光标置末尾） */
    function render() {
      el.value = format(raw);
      el.dataset.raw = String(raw);
      // 值是按顺序追加出来的，光标放末尾才是符合直觉的位置
      try {
        const len = el.value.length;
        el.setSelectionRange(len, len);
      } catch (e) {
        /* 某些环境（如未挂载 DOM）不支持 setSelectionRange，忽略 */
      }
    }

    /** 通知外部（值 + 精确值文本） */
    function notify() {
      if (o.onChange) o.onChange(raw, group(raw));
      if (o.onExact) o.onExact(group(raw));
    }

    /** 用数字缓冲提交一个新值 */
    function commitFromBuffer() {
      // 去掉前导零（"007" → "7"），但单独的 "0" 要保留
      let b = digitBuf.replace(/^0+(?=\d)/, '');
      digitBuf = b;
      const v = b === '' ? 0 : parseInt(b, 10);
      raw = clamp(isNaN(v) ? 0 : v);
      render();
      notify();
    }

    /** 提交一个直接给定的数值（自由输入/外部赋值走这里） */
    function commitValue(n, syncBuf) {
      raw = clamp(Math.floor(+n || 0));
      if (syncBuf) digitBuf = String(raw);
      render();
      notify();
    }

    // ---- 键盘：数字/退格/删除 完全由本控件接管 ----
    el.addEventListener('keydown', (ev) => {
      // 组合键（复制/粘贴/全选/撤销）交给浏览器默认行为
      if (ev.ctrlKey || ev.metaKey || ev.altKey) return;
      // 输入法组合态（拼音/五笔还没上屏）：绝不能拦截，
      // 否则用户打 "wan" 想输出「万」时按键被吃掉，中文打不出来。
      // ev.isComposing 在现代浏览器可用；keyCode=229 是老浏览器的组合态标志。
      if (ev.isComposing || ev.keyCode === 229) return;

      // 数字键：追加到缓冲
      if (/^[0-9]$/.test(ev.key)) {
        ev.preventDefault();
        // 当前是 "0" 时，再按数字应替换而不是变成 "0x"
        if (digitBuf === '0') digitBuf = '';
        // 防止超出安全整数范围（1e15 已远超任何真实额度）
        if (digitBuf.length >= 15) return;
        digitBuf += ev.key;
        commitFromBuffer();
        return;
      }

      // 退格：从缓冲末尾删一位
      if (ev.key === 'Backspace') {
        ev.preventDefault();
        digitBuf = digitBuf.slice(0, -1);
        commitFromBuffer();
        return;
      }

      // Delete：清空（Delete 的语义是「删除当前内容」，光标在末尾时等同全清）
      if (ev.key === 'Delete') {
        ev.preventDefault();
        digitBuf = '';
        commitFromBuffer();
        return;
      }

      // 回车：立即生效（值已实时更新，这里只做「确认」的收尾）
      if (ev.key === 'Enter') {
        ev.preventDefault();
        notify();
        el.blur();
        return;
      }

      // 其它按键（小数点、中文单位等）放行，交给 input 事件解析
    });

    // ---- 输入事件：处理粘贴、小数点、中文单位等自由输入 ----
    el.addEventListener('input', () => {
      const text = el.value;
      const v = parse(text);
      if (isNaN(v)) {
        // 解析不了（如 "1." 中间态、或非法字符）：
        // 数字中间态允许停留，非法字符则回滚到上次有效显示
        if (!/^[\d.]+[千万亿]?$/.test(text.trim())) {
          render();
        }
        return;
      }
      // 纯数字：同步缓冲，便于后续继续追加
      if (/^\d+$/.test(text.trim())) {
        digitBuf = text.trim().replace(/^0+(?=\d)/, '');
        raw = clamp(parseInt(digitBuf || '0', 10));
        // 纯数字时若已可进位，立即格式化（这就是「边打边转」）
        render();
        notify();
        return;
      }
      // 带单位/小数：自由输入，同步缓冲为该数值
      freeText = text;
      raw = clamp(v);
      digitBuf = String(raw);
      render();
      notify();
    });

    // ---- 失焦：把中间态（如 "1."）规范成最终显示 ----
    el.addEventListener('blur', () => {
      const v = parse(el.value);
      if (!isNaN(v)) {
        raw = clamp(v);
        digitBuf = String(raw);
      }
      render();
      notify();
    });

    // ---- 滚轮：按当前数量级步进（大额度下按 1 步进毫无意义）----
    el.addEventListener('wheel', (ev) => {
      // 只在聚焦时响应，避免滚动弹窗时误改数值
      if (document.activeElement !== el) return;
      ev.preventDefault();
      const step = raw >= 1e8 ? 1e8 : raw >= 1e4 ? 1e4 : raw >= 1e3 ? 1e3 : 1;
      commitValue(raw + (ev.deltaY < 0 ? step : -step), true);
    }, { passive: false });

    // 提交时读真值（绝不解析显示文本）
    el.getRawValue = () => raw;
    el.setRawValue = (n) => commitValue(n, true);

    render();
    notify();
    return el;
  }

  return { format, parse, group, bind };
})();

// 供 Node 环境单测使用（浏览器里 module 不存在，走上面的全局变量）
if (typeof module !== 'undefined' && module.exports) {
  module.exports = NumUnitInput;
}
