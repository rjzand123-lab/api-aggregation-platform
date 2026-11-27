/* 请求日志 · 展开模式渲染（逐条明细）
 *
 * 「查看请求」→ 按需读取载荷：runtime/logs/payload/ 文件优先（完整未截断），
 * 文件缺失/老数据回落库内正文（可能已被 65535 截断）。
 *
 * 性能约束（重要，勿回退）：
 *   载荷常有数 MB——一个长对话（600+ 条消息）请求体 ≈1.4MB，美化后约 190 万字符、
 *   1.9 万行；若整段塞进 <pre> 由浏览器排版，实测单次强制布局耗时约 1.3 秒
 *   （本机 Chromium 157，服务器级 CPU），低配浏览器会直接卡死甚至未响应。
 *   因此这里只渲染前 PREVIEW_MAX 字符的预览，完整内容一律走「复制全文 / 下载」，
 *   既不丢数据，也不让主线程排版爆掉。
 */
'use strict';
{
  const PREVIEW_MAX = 200000; // 预览字符上限（20 万字符布局 <100ms）

  /** 格式化：合法 JSON 美化缩进，否则原样返回；空值返回 '' */
  function prettify(raw) {
    if (raw === null || raw === undefined) return '';
    try { return JSON.stringify(JSON.parse(raw), null, 2); } catch { return String(raw); }
  }

  /** 按行边界截断，返回 {text, dropped}；dropped=省略字符数（0 表示未截断） */
  function clip(text, max) {
    if (text.length <= max) return { text, dropped: 0 };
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

  /** 下载为本地文件 */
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

  /** 载荷来源提示文案 */
  function sourceNote(d) {
    if (d.source === 'file') return '载荷文件（runtime/logs/payload/，完整未截断）';
    if (d.source === 'db_fallback') return '载荷文件已清理，回落数据库（可能已截断）';
    if (d.source === 'db' && d.truncated) return '数据库老数据（正文已按 65535 截断，尾部参数丢失）';
    return '数据库老数据（未截断）';
  }

  /** 体积/行数摘要 + 预览截断说明 */
  function metaHtml(reqFull, errFull, reqClip, errClip) {
    const errInfo = errFull === '' ? '无' : sizeText(errFull.length) + ' / ' + errFull.split('\n').length + ' 行';
    const reqInfo = reqFull === '' ? '无' : sizeText(reqFull.length) + ' / ' + reqFull.split('\n').length + ' 行';
    const cutNote = (reqClip.dropped || errClip.dropped)
      ? '<br>预览上限 ' + sizeText(PREVIEW_MAX) + '：'
        + (reqClip.dropped ? '请求体省略 ' + sizeText(reqClip.dropped) : '')
        + (reqClip.dropped && errClip.dropped ? '，' : '')
        + (errClip.dropped ? '错误体省略 ' + sizeText(errClip.dropped) : '')
        + '。完整内容请用上方「复制全文 / 下载」。'
      : '';
    return App.esc('请求体 ' + reqInfo + ' · 上游错误体 ' + errInfo) + cutNote;
  }

  /** 预览块统一样式 */
  const PRE_STYLE = 'white-space:pre-wrap;word-break:break-all;font-size:13px;line-height:1.5;'
    + 'max-height:40vh;overflow:auto;background:#1e1e1e;color:#d4d4d4;padding:16px;border-radius:6px;';

  /** 「查看请求」→ 读取载荷并弹窗展示（大载荷只渲染预览） */
  async function openPayload(logId, btn) {
    btn.disabled = true;
    let d;
    try {
      d = await Api.call('/api/admin.php?route=log_payload&id=' + logId);
    } catch (e) {
      btn.disabled = false;
      App.flash((e && e.message) || '读取载荷失败', true);
      return;
    }
    if (d.source === 'none') {
      btn.disabled = false;
      App.flash('该记录没有载荷（未记录请求体/上游响应）', true);
      return;
    }

    const reqFull = prettify(d.request_body);
    const errFull = prettify(d.upstream_error);
    const reqClip = clip(reqFull, PREVIEW_MAX);
    const errClip = clip(errFull, PREVIEW_MAX);

    // 对话视图（2026-11-27 新增）：把 messages 解析成「系统提示词 / 轮次」，
    // 不再让人在几十 KB 的 JSON 里找 "role":"user"。
    //
    // 解析用**原始** request_body（未美化的 JSON 文本），解析失败返回 null，
    // 此时对话视图给出明确说明并引导切到原始 JSON —— 绝不显示空白
    // （空白会让人误以为「这条日志没内容」，而真相是「它不是合法 JSON」）。
    const parsed = (typeof LogPayloadRounds !== 'undefined')
      ? LogPayloadRounds.parseText(String(d.request_body || ''))
      : null;
    const convHtml = (typeof LogPayloadView !== 'undefined')
      ? LogPayloadView.render(parsed)
      : '<div style="opacity:.8;">（对话视图脚本未加载，请刷新页面）</div>';

    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>请求载荷</h3>
        <p class="modal-sub">${App.esc(sourceNote(d))}。可在「对话视图」按轮次阅读，或切到「原始 JSON」查看原文（两者内容一致，对话视图只是把它排版成可读形式）。</p>
        <p class="modal-sub">${metaHtml(reqFull, errFull, reqClip, errClip)}</p>
        <div class="pl-tabs" role="tablist" style="display:flex;gap:6px;margin:10px 0 0;">
          <button class="btn sm" type="button" id="pl-tab-conv" role="tab" aria-selected="true">对话视图</button>
          <button class="btn sm ghost" type="button" id="pl-tab-raw" role="tab" aria-selected="false">原始 JSON</button>
        </div>
        <div id="pl-pane-conv">${convHtml}</div>
        <div id="pl-pane-raw" style="display:none;">
          <div class="modal-actions" style="justify-content:flex-start;">
            <button class="btn ghost" type="button" id="pl-copy-req">复制请求体全文</button>
            <button class="btn ghost" type="button" id="pl-dl-req">下载请求体 JSON</button>
            ${errFull === '' ? '' : '<button class="btn ghost" type="button" id="pl-copy-err">复制错误体全文</button>'}
          </div>
          <h4 style="margin:10px 0 4px;">请求体（原始 JSON）</h4>
          <pre id="pl-req" style="${PRE_STYLE}"></pre>
          <h4 style="margin:10px 0 4px;">上游错误体</h4>
          <pre id="pl-err" style="${PRE_STYLE}"></pre>
        </div>
      </div>`);

    // 对话视图的懒渲染挂载：工具/复杂参数默认只有摘要行，展开时才写正文。
    // 必须在这里调用（弹窗 DOM 已插入后），否则没有元素可绑事件。
    const convPaneEl = document.getElementById('pl-pane-conv');
    if (convPaneEl && typeof LogPayloadView !== 'undefined' && LogPayloadView.attach) {
      LogPayloadView.attach(convPaneEl, parsed);
    }

    // Tab 切换：只改 display，不重建 DOM（重建会让大段 pre 重新排版一次）
    const convBtn = document.getElementById('pl-tab-conv');
    const rawBtn = document.getElementById('pl-tab-raw');
    const convPane = document.getElementById('pl-pane-conv');
    const rawPane = document.getElementById('pl-pane-raw');
    const showTab = conv => {
      if (!convPane || !rawPane) return;
      convPane.style.display = conv ? '' : 'none';
      rawPane.style.display = conv ? 'none' : '';
      if (convBtn) { convBtn.classList.toggle('ghost', !conv); convBtn.setAttribute('aria-selected', conv ? 'true' : 'false'); }
      if (rawBtn) { rawBtn.classList.toggle('ghost', conv); rawBtn.setAttribute('aria-selected', conv ? 'false' : 'true'); }
    };
    if (convBtn) convBtn.addEventListener('click', () => showTab(true));
    if (rawBtn) rawBtn.addEventListener('click', () => showTab(false));

    // 大文本用 textContent 写入：不经过 HTML 实体解码，也不产生巨型 innerHTML 字符串
    const preReq = document.getElementById('pl-req');
    const preErr = document.getElementById('pl-err');
    if (preReq) preReq.textContent = reqFull === '' ? '（无）' : reqClip.text;
    if (preErr) preErr.textContent = errFull === '' ? '（无）' : errClip.text;

    const copyBtn = (id, text) => {
      const el = document.getElementById(id);
      if (!el) return;
      if (text === '') { el.disabled = true; el.textContent = '请求体为空'; return; }
      el.addEventListener('click', () => App.copyText(text));
    };
    copyBtn('pl-copy-req', reqFull);
    copyBtn('pl-copy-err', errFull);
    const dl = document.getElementById('pl-dl-req');
    if (dl) {
      if (reqFull === '') dl.disabled = true;
      else dl.addEventListener('click', () => download('log-' + logId + '-request.json', reqFull));
    }

    btn.disabled = false;
  }

  function renderExpanded(tbody, groups, T, tokCell) {
    tbody.innerHTML = groups.map(g => {
      const i = g.items[0];
      const hasBody = +i.has_payload === 1 || (i.request_body && i.request_body !== '');
      return `
      <tr>
        <td class="mono" title="接收 ${T(i.recv_at || '-')} → 发送上游 ${T(i.sent_at || '-')} → 上游返回 ${T(i.resp_at || '-')}">${T(i.recv_at || i.requested_at || i.created_at)}</td>
        <td class="mono" title="写入日志的时刻（含上游响应+排队延迟）">${T(i.created_at)}</td>
        <td>${T(i.client_name || '-')}</td>
        <td>${T(i.source_name || '-')}</td>
        <td>${T(i.source_key_note || '-')}</td>
        <td class="mono">${T(i.model)}</td>
        <td>${+i.stream ? '✓' : '—'}</td>
        <td>${+i.status ? '<span class="badge ok">成功</span>' : '<span class="badge err">失败</span>'}</td>
        <td>${+i.status_code}</td>
        <td title="上游耗时 ${+i.response_ms}ms｜首字 ${+i.ttft_ms >= 0 ? (+i.ttft_ms + 'ms') : '非流式/未捕获'}（前段开销 = 发送上游 − 接收，见首列提示）">${+i.response_ms}ms${+i.ttft_ms >= 0 ? ` <span class="muted">(首字 ${+i.ttft_ms}ms)</span>` : ''}</td>
        <td class="mono">${tokCell(i)}</td>
        ${window.LogsDiag ? window.LogsDiag.cell(i, T) : '<td class="muted">—</td>'}
        <td class="muted" style="max-width:420px;white-space:pre-wrap;word-break:break-word;line-height:1.55;" title="${T(i.error_message)}">${T(i.error_message)}</td>
        <td>${hasBody ? '<button class="btn ghost log-view-btn" data-log-id="' + (+i.id) + '">查看请求</button>' : '<span class="muted">—</span>'}</td>
      </tr>`;
    }).join('');
    tbody.querySelectorAll('.log-view-btn').forEach(btn => {
      btn.addEventListener('click', () => openPayload(+btn.dataset.logId, btn));
    });
  }

  // openPayload 必须导出：合并视图的明细弹窗要复用它打开载荷
  // （否则「按窗口合并」模式下载荷入口依然缺失，这正是用户反馈的问题）
  window.LogsRender = { ...(window.LogsRender || {}), renderExpanded, openPayload };
}
