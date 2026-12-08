/* ============================================================
   调试浮层 · 样式表
   ------------------------------------------------------------
   本文件从 debug-overlay.js 拆出（原文件 352 行 > 200 行硬上限）。
   职责：只存放调试按钮与浮层面板的 CSS 文本，由 debug-overlay.js
        注入到 <head>（`DbgOverlayCss` 字符串）。
   加载顺序：本文件须先于 debug-overlay.js。
   ============================================================ */
'use strict';

window.DbgOverlayCss = '' +
  /* 顶栏调试按钮：与 .theme-toggle 同一视觉语言 */
  '#dbg-btn{display:inline-flex;align-items:center;justify-content:center;gap:5px;height:28px;' +
  'padding:0 9px;border-radius:7px;border:1px solid var(--line);background:var(--bg-2);' +
  'color:var(--ink-dim);cursor:pointer;font-size:var(--fs-1, 11px);font-family:inherit;line-height:1;' +
  'transition:color .15s,border-color .15s,background .15s,transform .14s;}' +
  '#dbg-btn:hover{color:var(--amber);border-color:var(--amber);background:rgba(var(--amber-rgb),.06);}' +
  '#dbg-btn:active{transform:scale(.95);}' +
  '#dbg-btn[aria-expanded="true"]{color:var(--amber);border-color:var(--amber);' +
  'background:rgba(var(--amber-rgb),.1);}' +
  '#dbg-btn .dbg-dot{width:6px;height:6px;border-radius:50%;background:var(--ok);flex:none;}' +
  '#dbg-btn .dbg-dot.warn{background:var(--amber);}' +
  '#dbg-btn .dbg-dot.err{background:var(--red);animation:dbg-pulse 1.4s infinite;}' +
  '#dbg-btn .dbg-n{font-variant-numeric:tabular-nums;font-weight:600;}' +
  '#dbg-btn .dbg-svg{width:13px;height:13px;fill:none;stroke:currentColor;stroke-width:2;' +
  'stroke-linecap:round;stroke-linejoin:round;}' +
  '@keyframes dbg-pulse{0%,100%{opacity:1}50%{opacity:.35}}' +

  /* 浮层容器：锚定在按钮下方，不参与文档流 */
  '#dbg-pop{position:fixed;z-index:120;width:min(560px,calc(100vw - 32px));' +
  'max-height:min(62vh,520px);display:none;flex-direction:column;overflow:hidden;' +
  'border-radius:12px;border:1px solid var(--line);background:var(--panel);' +
  'box-shadow:var(--shadow-lg);backdrop-filter:blur(14px);-webkit-backdrop-filter:blur(14px);}' +
  '#dbg-pop.is-open{display:flex;animation:dbg-in .16s ease-out;}' +
  '@keyframes dbg-in{from{opacity:0;transform:translateY(-6px) scale(.985);}' +
  'to{opacity:1;transform:none;}}' +
  /* 指向锚点按钮的小三角 */
  '#dbg-pop::before{content:"";position:absolute;top:-6px;right:22px;width:11px;height:11px;' +
  'background:var(--panel);border-left:1px solid var(--line);border-top:1px solid var(--line);' +
  'transform:rotate(45deg);}' +

  '.dbg-pop-head{display:flex;align-items:center;gap:9px;padding:11px 14px;flex:none;' +
  'border-bottom:1px solid var(--line-soft);}' +
  '.dbg-pop-title{font-weight:700;font-size:var(--fs-1, 11px);color:var(--ink);}' +
  '.dbg-pop-sub{font-size:var(--fs-1, 11px);color:var(--ink-faint);font-family:var(--mono);}' +
  '.dbg-pop-spacer{flex:1;}' +
  '.dbg-mini{padding:3px 9px;border-radius:6px;border:1px solid var(--line);background:transparent;' +
  'color:var(--ink-dim);cursor:pointer;font-size:var(--fs-1, 11px);font-family:inherit;transition:all .14s;}' +
  '.dbg-mini:hover{color:var(--amber);border-color:var(--amber);background:rgba(var(--amber-rgb),.07);}' +
  '.dbg-close{width:24px;height:24px;padding:0;display:inline-flex;align-items:center;' +
  'justify-content:center;font-size:var(--fs-1, 11px);line-height:1;}' +

  '.dbg-pop-body{padding:10px 14px 14px;overflow:auto;min-height:0;flex:1 1 auto;}' +
  // 「显示哪些错误」的过滤条（2026-12-08）：吸顶，滚长列表时仍可切
  '.dbg-filters{display:flex;gap:6px;flex-wrap:wrap;align-items:center;' +
  'padding:6px 0 8px;margin-bottom:4px;border-bottom:1px solid var(--line-soft);' +
  'position:sticky;top:0;background:var(--panel);z-index:2;}' +
  '.dbg-filters-t{color:var(--ink-faint);font-size:var(--fs-1, 11px);}' +
  '.dbg-chk{display:inline-flex;align-items:center;gap:4px;cursor:pointer;' +
  'padding:3px 8px;border-radius:6px;border:1px solid var(--line-soft);' +
  'font-size:var(--fs-1, 11px);color:var(--ink-faint);user-select:none;}' +
  '.dbg-chk input{margin:0;width:12px;height:12px;cursor:pointer;}' +
  '.dbg-chk.on{color:var(--ink);border-color:var(--teal);background:rgba(var(--teal-rgb),.08);}' +
  '.dbg-sec{margin:10px 0 4px;color:var(--ink-faint);font-size:var(--fs-1, 11px);letter-spacing:.4em;' +
  'text-transform:uppercase;}' +
  '.dbg-grp{margin:8px 0 3px;color:var(--ink-dim);font-size:var(--fs-1, 11px);font-weight:600;}' +
  '.dbg-item{padding:7px 10px;margin:5px 0;border-left:3px solid var(--red);' +
  'background:rgba(var(--red-rgb),.06);border-radius:0 5px 5px 0;}' +
  '.dbg-item.warn{border-left-color:var(--amber);background:rgba(var(--amber-rgb),.06);}' +
  '.dbg-item .h{display:flex;gap:8px;flex-wrap:wrap;align-items:baseline;}' +
  '.dbg-item .t{color:var(--ink-faint);font-size:var(--fs-1, 11px);font-family:var(--mono);}' +
  '.dbg-item .scr{color:var(--teal);font-weight:600;font-size:var(--fs-1, 11px);}' +
  '.dbg-item .act{color:var(--mid);font-size:var(--fs-1, 11px);}' +
  '.dbg-item .st{color:var(--red);font-weight:600;font-size:var(--fs-1, 11px);}' +
  '.dbg-item .m{margin-top:4px;color:var(--ink);font-size:var(--fs-1, 11px);white-space:pre-wrap;' +
  'word-break:break-all;line-height:1.55;}' +
  '.dbg-item .raw{margin-top:4px;color:var(--ink-faint);font-size:var(--fs-1, 11px);white-space:pre-wrap;' +
  'word-break:break-all;max-height:110px;overflow:auto;font-family:var(--mono);' +
  'background:var(--bg-2);border-radius:5px;padding:6px 8px;}' +
  '.dbg-empty{color:var(--ink-faint);padding:22px 4px;text-align:center;font-size:var(--fs-1, 11px);}';
