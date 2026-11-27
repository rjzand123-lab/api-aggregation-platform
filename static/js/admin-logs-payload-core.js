/* ============================================================
   API聚合网站 · 请求载荷「对话视图」共用核心
   ------------------------------------------------------------
   只放渲染**共用**的东西：样式常量、转义、字数摘要、单条消息块。
   拆出来是因为「轻量展示」（system/轮次）与「重内容懒渲染」
   （工具/参数）分属两个文件，两者都要用这些常量。

   为什么拆文件：admin-logs-payload-view.js 曾到 239 行，
   超过项目 200 行硬上限。按职责拆比压缩行数更合适——
   这两部分的性能诉求完全相反（一个要立刻渲染，一个必须懒加载）。
   ============================================================ */
'use strict';

const LogPayloadViewCore = (() => {

  const CARD = 'border:1px solid var(--line,#333);border-radius:8px;padding:10px 12px;margin:8px 0;';
  const ROLE_STYLE = {
    user: 'background:rgba(64,128,255,.10);border-left:3px solid #4a8cff;',
    assistant: 'background:rgba(64,200,120,.08);border-left:3px solid #3fb950;',
  };
  const ROLE_NAME = { user: '用户', assistant: '助手', tool: '工具', function: '工具' };
  const PRE = 'white-space:pre-wrap;word-break:break-word;font-size:13px;line-height:1.6;'
    + 'margin:6px 0 0;max-height:320px;overflow:auto;background:rgba(0,0,0,.18);'
    + 'padding:8px 10px;border-radius:6px;';

  const esc = s => (typeof App !== 'undefined' && App.esc) ? App.esc(s) : String(s == null ? '' : s);

  /** 字数/行数摘要，让人一眼知道这条有多长 */
  function sizeOf(text) {
    const s = text || '';
    return s.length + ' 字 / ' + (s ? s.split('\n').length : 0) + ' 行';
  }

  /** 一条消息块（角色名 + 摘要 + 正文） */
  function msgBlock(role, text, extra) {
    const name = ROLE_NAME[role] || role || '未知';
    const style = CARD + (ROLE_STYLE[role] || '');
    return `<div style="${style}">
      <div style="display:flex;justify-content:space-between;gap:8px;align-items:baseline;">
        <strong>${esc(name)}</strong>
        <span style="font-size:12px;opacity:.65;">${esc(sizeOf(text))}${extra || ''}</span>
      </div>
      <pre style="${PRE}">${esc(text || '（空）')}</pre>
    </div>`;
  }

  return { CARD, ROLE_STYLE, ROLE_NAME, PRE, esc, sizeOf, msgBlock };
})();
