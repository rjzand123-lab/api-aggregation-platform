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

   拆分（2026-12-07，原文件 292 行超 240 死线）：
     本文件保留「对外接口 + 设计说明」，具体实现按职责拆到两份：
       · num-unit-input-format.js  —— 纯函数：format / parse / group（不碰 DOM）
       · num-unit-input-bind.js    —— 输入框事件绑定：键盘/输入/失焦/滚轮
     两者都必须在**本文件之前**加载（本文件在顶层解构它们）。
     全局变量 NumUnitInput 的对外形状不变（format / parse / group / bind），
     调用方（admin-user-grant-inputs.js 等）无需改动。
   ============================================================ */
'use strict';

// 组装：NumUnitBind 在加载时已拿到 NumUnitFormat（所以 format 文件必须排在
// bind 文件之前），这里只是把两者的对外形状拼成原来的全局对象。
const NumUnitInput = (() => {
  const { format, parse, group } = NumUnitFormat;
  const { bind } = NumUnitBind;

  return { format, parse, group, bind };
})();

// 供 Node 环境单测使用（浏览器里 module 不存在，走上面的全局变量）
if (typeof module !== 'undefined' && module.exports) {
  module.exports = NumUnitInput;
}
