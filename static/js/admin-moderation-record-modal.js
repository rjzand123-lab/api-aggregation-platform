/* ============================================================
   管理后台 · 内容安全 / 违规记录「查看请求」弹窗
   ------------------------------------------------------------
   违规记录表原来只显示一个 payload_file 路径，要判断「误伤还是真违规」
   只能 SSH 上去翻文件。本文件把留证请求体读回来，按「对话视图 / 原始
   JSON」两个 TAB 展示，并显示命中规则与命中词。

   复用请求日志页的展示组件（LogPayloadRounds / LogPayloadView /
   LogPayloadViewCore），不另写一套消息渲染。
   依赖：common.js、common-modal.js、api.js、admin-common.js、
         admin-logs-payload-core.js、admin-logs-payload-heavy.js、
         admin-logs-payload-view.js、admin-logs-rounds.js
   ============================================================ */
'use strict';

const AdminModerationRecordModal = (() => {
  const PREVIEW_MAX = 200000;
  const PRE_STYLE = 'white-space:pre-wrap;word-break:break-all;font-size:var(--fs-1, 11px);line-height:1.5;'
    + 'max-height:40vh;overflow:auto;background:#1e1e1e;color:#d4d4d4;padding:16px;border-radius:6px;';

  const T = v => App.esc(v === null || v === undefined ? '' : String(v));

  function matchedChips(rec) {
    const list = Array.isArray(rec.matched) ? rec.matched : [];
    if (!list.length) return '<span style="opacity:.6;">未记录（旧记录）</span>';
    return list.map(x => '<span class="badge warn sm">' + T(x) + '</span>').join(' ');
  }

  function open(file, rec) {
    if (!file) { App.flash('这条记录没有请求体文件', true); return; }
    Api.call('/api/admin.php?route=moderation_record&file=' + encodeURIComponent(file), {}, true)
      .then(d => show(String((d && d.request_body) || ''), rec || {}, file))
      .catch(e => App.flash((e && e.message) || '读取请求体失败', true));
  }

  function show(raw, rec, file) {
    const core = typeof LogPayloadViewCore !== 'undefined' ? LogPayloadViewCore : null;
    const full = core ? core.prettify(raw) : raw;
    const parsed = (typeof LogPayloadRounds !== 'undefined') ? LogPayloadRounds.parseText(raw) : null;
    const conv = (typeof LogPayloadView !== 'undefined') ? LogPayloadView.render(parsed)
      : '<div style="opacity:.8;">（对话视图脚本未加载，请刷新页面）</div>';
    const clip = core ? core.clip(full, PREVIEW_MAX)
      : { text: full.slice(0, PREVIEW_MAX), dropped: Math.max(0, full.length - PREVIEW_MAX) };

    const result = rec.blocked ? '<span class="badge err sm">已拦截</span>'
      : '<span class="badge warn sm">仅可疑</span>';
    const note = clip.dropped
      ? '<br>预览上限 ' + (core ? core.sizeText(PREVIEW_MAX) : PREVIEW_MAX) + '：省略 '
        + (core ? core.sizeText(clip.dropped) : clip.dropped) + '，完整内容请用「复制全文 / 下载」。'
      : '';

    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>违规记录详情</h3>
        <p class="modal-sub">${T(rec.time)} · ${T(rec.username || ('#' + rec.user_id))} · ${result}
          · 分数 ${T(rec.score || 0)} · 源 ${T(rec.source_name)} / ${T(rec.model)}</p>
        <p class="modal-sub">命中规则：${T((rec.labels || []).join('、'))}　命中词：${matchedChips(rec)}
          ${rec.ip ? '　IP：' + T(rec.ip) : ''}</p>
        <p class="modal-sub">${T(core ? core.sizeOf(full) : (full.length + ' 字'))}${note}</p>
        <div class="pl-tabs" role="tablist" style="display:flex;gap:6px;margin:10px 0 0;">
          <button class="btn sm" type="button" id="mr-tab-conv" role="tab" aria-selected="true">对话视图</button>
          <button class="btn sm ghost" type="button" id="mr-tab-raw" role="tab" aria-selected="false">原始 JSON</button>
        </div>
        <div id="mr-conv">${conv}</div>
        <div id="mr-raw" style="display:none;">
          <div class="modal-actions" style="justify-content:flex-start;">
            <button class="btn ghost" type="button" id="mr-copy">复制全文</button>
            <button class="btn ghost" type="button" id="mr-dl">下载 JSON</button>
          </div>
          <pre id="mr-pre" style="${PRE_STYLE}"></pre>
        </div>
      </div>`);

    const convPane = document.getElementById('mr-conv');
    if (convPane && typeof LogPayloadView !== 'undefined' && LogPayloadView.attach) {
      LogPayloadView.attach(convPane, parsed);
    }

    const convBtn = document.getElementById('mr-tab-conv');
    const rawBtn = document.getElementById('mr-tab-raw');
    const rawPane = document.getElementById('mr-raw');
    const showTab = convOn => {
      if (!convPane || !rawPane) return;
      convPane.style.display = convOn ? '' : 'none';
      rawPane.style.display = convOn ? 'none' : '';
      if (convBtn) { convBtn.classList.toggle('ghost', !convOn); convBtn.setAttribute('aria-selected', convOn ? 'true' : 'false'); }
      if (rawBtn) { rawBtn.classList.toggle('ghost', convOn); rawBtn.setAttribute('aria-selected', convOn ? 'false' : 'true'); }
    };
    if (convBtn) convBtn.addEventListener('click', () => showTab(true));
    if (rawBtn) rawBtn.addEventListener('click', () => showTab(false));

    const pre = document.getElementById('mr-pre');
    if (pre) pre.textContent = full === '' ? '（无）' : clip.text;

    const copy = document.getElementById('mr-copy');
    if (copy) copy.addEventListener('click', () => App.copyText(full));
    const dl = document.getElementById('mr-dl');
    if (dl) {
      dl.addEventListener('click', () => {
        const name = 'moderation-' + String(file).replace(/[^A-Za-z0-9._-]/g, '_');
        if (core) core.download(name, full);
      });
    }
  }

  return { open };
})();
