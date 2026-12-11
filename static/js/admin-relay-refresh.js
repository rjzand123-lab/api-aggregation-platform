/* ============================================================
   管理后台 · 反代渠道一键续期弹窗（WorkBuddy / Trae）
   职责：逐个账号用 refreshToken 换新 token，展示成功/失败与过期时间。
   安全：接口不返回 token；本文件也不读取/显示任何凭据内容。
   依赖：common.js（App.modal/App.esc/App.flash）、api.js、admin-common.js。
   ============================================================ */
'use strict';

const RelayRefresh = (() => {
  const T = App.esc;

  function fmtMs(ms) {
    ms = +ms || 0;
    if (!ms) return '未知';
    try { return new Date(ms).toLocaleString(); } catch (e) { return '未知'; }
  }

  function render(d) {
    const rows = (d.items || []).map(it => {
      const ok = !!it.ok;
      const color = ok ? '#3f9d6b' : '#c0564c';
      return '<tr>' +
        '<td><b>' + (T(it.note || '') || '<span class="muted">未命名</span>') + '</b>' +
          (it.username ? '<br><span class="muted" style="font-size:var(--fs-1, 11px);">' + T(it.username) + '</span>' : '') + '<br>' +
          '<span class="muted" style="font-size:var(--fs-1, 11px);">#' + (+it.id || 0) +
          (it.has_refresh ? ' · 有 refreshToken' : ' · 无 refreshToken') + '</span></td>' +
        '<td style="color:' + color + ';white-space:nowrap;">' + (ok ? '续期成功' : '失败') + '</td>' +
        '<td style="white-space:nowrap;">' + T(fmtMs(it.old_expires_at_ms)) + '</td>' +
        '<td style="white-space:nowrap;">' + T(ok ? fmtMs(it.new_expires_at_ms) : '—') + '</td>' +
        '<td>' + T(it.error || '—') + '</td>' +
        '</tr>';
    }).join('');

    const html = '<div class="modal">' +
      '<h3>一键续期 · ' + T(d.name || '') + '</h3>' +
      '<p class="modal-sub">共 ' + (+d.total || 0) + ' 个账号，成功 ' + (+d.ok_count || 0) +
        '，失败 ' + (+d.failed_count || 0) + '。接口只返回状态，不返回 token。</p>' +
      '<div style="max-height:52vh;overflow:auto;">' +
        '<table style="width:100%;font-size:var(--fs-1, 11px);margin:0;">' +
          '<thead><tr>' +
            '<th style="text-align:left;">账号</th>' +
            '<th style="text-align:left;">结果</th>' +
            '<th style="text-align:left;">旧过期</th>' +
            '<th style="text-align:left;">新过期</th>' +
            '<th style="text-align:left;">说明</th>' +
          '</tr></thead>' +
          '<tbody>' + (rows || '<tr><td colspan="5" class="empty">没有启用中的账号</td></tr>') + '</tbody>' +
        '</table>' +
      '</div>' +
      '<div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div>' +
      '</div>';
    App.modal(html);
  }

  async function open(id) {
    const close = App.modal(
      '<div class="modal"><h3>正在续期…</h3>' +
      '<p class="modal-sub">逐个账号用 refreshToken 换取新 token，最多约 60 秒，请不要关闭页面。</p></div>',
      false
    );
    try {
      const d = await Api.call('/api/admin?route=relay_refresh_all', {
        method: 'POST', body: { id }, csrf: true,
      });
      close();
      render(d);
    } catch (e) {
      close();
      App.flash(e.message || '续期失败', true);
    }
  }

  return { open, render, fmtMs };
})();
