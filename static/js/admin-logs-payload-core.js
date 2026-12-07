/* ============================================================
   API聚合网站 · 请求载荷「对话视图」共用核心
   ------------------------------------------------------------
   只放渲染**共用**的东西：样式常量、转义、字数摘要、单条消息块，
   以及「载荷文本怎么处理」的四个纯函数（美化/截断/体积/下载）。
   后四个原在 user-logs-payload.js 与 admin-logs-payload-modal.js 各一份、
   逐字相同（2026-12-07 重复代码自查），收在这里是因为两页都加载本文件，
   且它已先于两个消费者加载（见 user/logs.html、yqapi/logs.html）。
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
  const PRE = 'white-space:pre-wrap;word-break:break-word;font-size:var(--fs-1, 12px);line-height:1.6;'
    + 'margin:6px 0 0;max-height:320px;overflow:auto;background:rgba(0,0,0,.18);'
    + 'padding:8px 10px;border-radius:6px;';

  // 转义用 common.js 的 App.esc（2026-12-07 重复代码自查）：本文件的两个页面
  // （yqapi/logs.html、user/logs.html）都先加载 common.js，那个 typeof 兜底从未走到
  const esc = App.esc;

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
        <span style="font-size:var(--fs-1, 12px);opacity:.65;">${esc(sizeOf(text))}${extra || ''}</span>
      </div>
      <pre style="${PRE}">${esc(text || '（空）')}</pre>
    </div>`;
  }

  /** 格式化：合法 JSON 美化缩进，否则原样返回；空值返回 '' */
  function prettify(raw) {
    if (raw === null || raw === undefined) return '';
    try { return JSON.stringify(JSON.parse(raw), null, 2); } catch (e) { return String(raw); }
  }

  /** 按行边界截断，返回 {text, dropped}；dropped=省略字符数（0 表示未截断） */
  function clip(text, max) {
    if (text.length <= max) return { text: text, dropped: 0 };
    let t = text.slice(0, max);
    const nl = t.lastIndexOf('\n');
    if (nl > max * 0.8) t = t.slice(0, nl); // 尽量停在整行，避免切出半行
    return { text: t, dropped: text.length - t.length };
  }

  /** 字节数 → 可读体积 */
  function sizeText(n) {
    if (n >= 1048576) return (n / 1048576).toFixed(2) + 'MB';
    if (n >= 1024) return (n / 1024).toFixed(1) + 'KB';
    return n + 'B';
  }

  /** 下载为本地文件（内容可达数 MB，只能走 Blob + 临时 <a>） */
  function download(name, text) {
    try {
      const url = URL.createObjectURL(new Blob([text], { type: 'application/json;charset=utf-8' }));
      const a = document.createElement('a');
      a.href = url;
      a.download = name;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10000);
    } catch (e) {
      App.flash('下载失败：' + ((e && e.message) || e), true);
    }
  }

  return { CARD, ROLE_STYLE, ROLE_NAME, PRE, esc, sizeOf, msgBlock, prettify, clip, sizeText, download };
})();
