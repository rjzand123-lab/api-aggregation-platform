/* ============================================================
   公告正文的轻量标记（announce-format.js）

   后台发公告时需要「划重点」——把关键数字、生效时间、影响范围
   标出来，否则整段灰字用户扫不到重点。

   ## 为什么不用 Markdown 库

   只需要两种标记，引一个解析器（几十 KB + 额外请求）不划算，
   而且 Markdown 能表达的太多，管理员误用反而乱。

   ## 支持的语法

     **文字**     加粗（关键结论）
     ==文字==     高亮（生效时间、数字）
     行首 - 或 ·  项目符号

   ## 安全

   顺序必须是「先转义，再替换标记」。反过来会留下 XSS 洞：
   管理员粘贴的 <script> 若在转义前就被替换处理，可能被当作标记的一部分。
   这里先 esc() 把 < > & 全部实体化，再在纯文本上做标记替换，
   最终插入的 HTML 只可能来自本文件定义的那几个标签。
   ============================================================ */
'use strict';

window.AnnounceFormat = (() => {
  /** HTML 转义（优先用 App.esc，保持一致） */
  function esc(s) {
    if (typeof App !== 'undefined' && App.esc) return App.esc(s);
    return String(s == null ? "" : s)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }

  /**
   * 正文 → 安全 HTML
   *
   * @param {string} text 公告正文（纯文本 + 轻量标记）
   * @returns {string} 可直接插入的 HTML
   */
  function toHTML(text) {
    // 第一步：整体转义。此后字符串里不可能再有真实标签。
    let s = esc(text);

    // 第二步：在已转义的纯文本上替换标记。
    // 用 [\s\S] 而非 . 来匹配：跨行内容也要能加粗。
    s = s.replace(/\*\*([\s\S]+?)\*\*/g, '<strong>$1</strong>');
    s = s.replace(/==([\s\S]+?)==/g, '<mark>$1</mark>');

    // 第三步：换行与项目符号
    s = s.replace(/\r\n/g, '\n');
    s = s.replace(/^\s*[-·]\s+(.+)$/gm, '<span class="af-li">$1</span>');
    s = s.replace(/\n/g, '<br>');
    return s;
  }

  /**
   * 摘要：剥掉标记后截断
   *
   * 列表里显示摘要时必须去掉 ** == 这些符号，否则用户看到一堆星号。
   */
  function plain(text, n) {
    const flat = String(text || '').replace(/\*\*|==/g, '').replace(/\s+/g, ' ').trim();
    return flat.length > n ? flat.slice(0, n) + '…' : flat;
  }

  return { toHTML, plain };
})();
