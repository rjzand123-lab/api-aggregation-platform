/* ============================================================
   个人中心 · 请求日志「查看请求」载荷弹窗
   ------------------------------------------------------------
   打开自己某次请求实际发往上游的请求体。数据来自
   /api/user.php?route=log_payload&id=N —— 后端在读盘之前就做归属
   校验（internal/httpsrv/userlogpayload.go），前端不承担任何权限判断。

   与管理员端 static/js/admin-logs-render.js 的 openPayload 是同一套
   展示思路（对话视图 + 原始 JSON + 复制/下载），但没有直接复用：
   那边的入口固定打 /api/admin.php 且依赖 admin-logs 页面的多个模块，
   用户端只需要「读自己一条记录」这一件事。

   性能约束（沿用管理端踩过的结论，勿回退）：
     一个长对话的请求体可达数 MB，美化后近 200 万字符。整段塞进 <pre>
     由浏览器排版，实测单次强制布局 1 秒以上，低配浏览器直接卡死。
     所以只渲染前 PREVIEW_MAX 字符的预览，完整内容走「复制全文 / 下载」。
   ============================================================ */
'use strict';

/* 显式挂到 window：顶层 const 在浏览器里是**脚本作用域**变量，不会成为
 * window 属性。调用方（user-logs.js）用 window.UserLogPayload 判断模块是否
 * 加载，若这里只写 const，那个判断永远为假 → 「查看请求」点了没反应。
 * 与 user-logs-amounts.js 的挂载方式保持一致。 */
window.UserLogPayload = (() => {

  const PREVIEW_MAX = 200000; // 预览字符上限（20 万字符布局 <100ms）
  const PRE_STYLE = 'white-space:pre-wrap;word-break:break-all;font-size:13px;line-height:1.5;'
    + 'max-height:40vh;overflow:auto;background:#1e1e1e;color:#d4d4d4;padding:16px;border-radius:6px;';
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));

  /** 合法 JSON 美化缩进，否则原样返回 */
  function prettify(raw) {
    if (raw === null || raw === undefined) return '';
    try { return JSON.stringify(JSON.parse(raw), null, 2); } catch (e) { return String(raw); }
  }

  /** 按行边界截断，返回 {text, dropped} */
  function clip(text, max) {
    if (text.length <= max) return { text: text, dropped: 0 };
    let t = text.slice(0, max);
    const nl = t.lastIndexOf('\n');
    if (nl > max * 0.8) t = t.slice(0, nl); // 尽量停在整行，避免切出半行
    return { text: t, dropped: text.length - t.length };
  }

  function sizeText(n) {
    if (n >= 1048576) return (n / 1048576).toFixed(2) + 'MB';
    if (n >= 1024) return (n / 1024).toFixed(1) + 'KB';
    return n + 'B';
  }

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

  /** 体积摘要（不含 HTML，调用方负责转义） */
  function metaText(reqFull, errFull) {
    const req = reqFull === '' ? '无' : sizeText(reqFull.length) + ' / ' + reqFull.split('\n').length + ' 行';
    const err = errFull === '' ? '无' : sizeText(errFull.length) + ' / ' + errFull.split('\n').length + ' 行';
    return '请求体 ' + req + ' · 上游错误体 ' + err;
  }

  /** 打开某条日志的载荷（btn 可为空；有则期间禁用防连点） */
  async function open(logId, btn) {
    if (btn) btn.disabled = true;
    let d;
    try {
      d = await Api.call('/api/user.php?route=log_payload&id=' + encodeURIComponent(logId));
    } catch (e) {
      if (btn) btn.disabled = false;
      App.flash((e && e.message) || '读取请求内容失败', true);
      return;
    }
    if (btn) btn.disabled = false;

    // 载荷缺失要说清原因，否则用户看到空白的「（无）」会以为按钮坏了。
    // source 由后端 payloadSource 判定：file=落盘文件、db=库里正文、
    // none=确实没有记录。文件被清理/权限不足时后端读不到会回落到库内正文，
    // 两者都空才走 none。
    if (d.source === 'none' || (d.request_body === '' && d.upstream_error === '')) {
      App.flash('该记录没有可查看的请求内容（载荷记录未开启或已被清理）', true);
      return;
    }

    const reqFull = prettify(d.request_body);
    const errFull = prettify(d.upstream_error);
    const reqClip = clip(reqFull, PREVIEW_MAX);
    const errClip = clip(errFull, PREVIEW_MAX);

    // 对话视图：把 messages 解析成「系统提示词 / 轮次」，避免在几十 KB 的
    // JSON 里找 role。解析失败返回 null，此时给明确说明并引导看原始 JSON。
    const parsed = (typeof LogPayloadRounds !== 'undefined')
      ? LogPayloadRounds.parseText(String(d.request_body || ''))
      : null;
    const convHtml = (typeof LogPayloadView !== 'undefined')
      ? LogPayloadView.render(parsed)
      : '<div style="opacity:.8;">（对话视图脚本未加载，请强制刷新页面）</div>';

    const cutNote = (reqClip.dropped || errClip.dropped)
      ? '<br>预览上限 ' + sizeText(PREVIEW_MAX) + '：'
        + (reqClip.dropped ? '请求体省略 ' + sizeText(reqClip.dropped) : '')
        + (reqClip.dropped && errClip.dropped ? '，' : '')
        + (errClip.dropped ? '错误体省略 ' + sizeText(errClip.dropped) : '')
        + '。完整内容请用上方「复制全文 / 下载」。'
      : '';

    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>请求内容</h3>
        <p class="modal-sub">这是你自己这次请求实际发往上游的内容。可在「对话视图」按轮次阅读，或切到「原始 JSON」看原文。</p>
        <p class="modal-sub">${T(metaText(reqFull, errFull))}${cutNote}</p>
        <div style="display:flex;gap:6px;margin:10px 0 0;">
          <button class="btn sm" type="button" id="up-tab-conv">对话视图</button>
          <button class="btn sm ghost" type="button" id="up-tab-raw">原始 JSON</button>
        </div>
        <div id="up-pane-conv">${convHtml}</div>
        <div id="up-pane-raw" style="display:none;">
          <div class="modal-actions" style="justify-content:flex-start;">
            <button class="btn ghost" type="button" id="up-copy-req">复制请求体全文</button>
            <button class="btn ghost" type="button" id="up-dl-req">下载请求体 JSON</button>
            ${errFull === '' ? '' : '<button class="btn ghost" type="button" id="up-copy-err">复制错误体全文</button>'}
          </div>
          <h4 style="margin:10px 0 4px;">请求体（原始 JSON）</h4>
          <pre id="up-req" style="${PRE_STYLE}"></pre>
          <h4 style="margin:10px 0 4px;">上游错误体</h4>
          <pre id="up-err" style="${PRE_STYLE}"></pre>
        </div>
      </div>`);

    // 对话视图的懒渲染挂载（弹窗 DOM 已插入后才能绑事件）
    const convPaneEl = document.getElementById('up-pane-conv');
    if (convPaneEl && typeof LogPayloadView !== 'undefined' && LogPayloadView.attach) {
      LogPayloadView.attach(convPaneEl, parsed);
    }

    // Tab 切换：只改 display，不重建 DOM（重建会让大段 pre 重新排版）
    const convBtn = document.getElementById('up-tab-conv');
    const rawBtn = document.getElementById('up-tab-raw');
    const convPane = document.getElementById('up-pane-conv');
    const rawPane = document.getElementById('up-pane-raw');
    const showTab = conv => {
      if (!convPane || !rawPane) return;
      convPane.style.display = conv ? '' : 'none';
      rawPane.style.display = conv ? 'none' : '';
      if (convBtn) { convBtn.classList.toggle('ghost', !conv); }
      if (rawBtn) { rawBtn.classList.toggle('ghost', conv); }
    };
    if (convBtn) convBtn.addEventListener('click', () => showTab(true));
    if (rawBtn) rawBtn.addEventListener('click', () => showTab(false));

    // 大文本用 textContent 写入：不产生巨型 innerHTML 字符串
    const preReq = document.getElementById('up-req');
    const preErr = document.getElementById('up-err');
    if (preReq) preReq.textContent = reqFull === '' ? '（无）' : reqClip.text;
    if (preErr) preErr.textContent = errFull === '' ? '（无）' : errClip.text;

    const bindCopy = (id, text, emptyLabel) => {
      const el = document.getElementById(id);
      if (!el) return;
      if (text === '') { el.disabled = true; el.textContent = emptyLabel; return; }
      el.addEventListener('click', () => App.copyText(text));
    };
    bindCopy('up-copy-req', reqFull, '请求体为空');
    bindCopy('up-copy-err', errFull, '错误体为空');
    const dl = document.getElementById('up-dl-req');
    if (dl) {
      if (reqFull === '') dl.disabled = true;
      else dl.addEventListener('click', () => download('log-' + logId + '-request.json', reqFull));
    }
  }

  return { open };
})();
