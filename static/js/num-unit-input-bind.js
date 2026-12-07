/* ============================================================
   管理后台 · 自动进位数字输入框 · 输入框事件绑定
   职责：把一个 <input> 变成「边输入边进位」控件——键盘数字/退格/删除
        接管、粘贴与小数的宽松解析、失焦规范化、滚轮按数量级步进，
        并对外暴露 el.getRawValue / el.setRawValue。
   关联：从 num-unit-input.js 拆出（原文件 292 行超死线，按职责拆三份）。
        format / parse / group 由 num-unit-input.js 注入，本文件不重复实现；
        对外只暴露工厂函数，全局 NumUnitInput.bind 由 num-unit-input.js 组装。
   ============================================================ */
'use strict';

const NumUnitBind = (({ format, parse, group }) => {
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

  return { bind };
})(NumUnitFormat);

// 供 Node 环境单测使用（浏览器里 module 不存在，走上面的全局变量）
if (typeof module !== 'undefined' && module.exports) {
  module.exports = NumUnitBind;
}
