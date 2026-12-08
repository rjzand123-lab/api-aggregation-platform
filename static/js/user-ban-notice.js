/* ============================================================
   用户端 · 概览页「API 权限暂停」站内信（2026-12-09）
   职责：登录后拉一次 moderation_notice；处于暂停状态就弹窗说明
         原因、影响范围与申诉入口。每个暂停事件每个浏览器会话只弹一次。
   依赖：common.js、common-modal.js、api.js、user-common.js
   ============================================================ */
'use strict';

(async () => {
  let d;
  try { d = await Api.call('/api/user.php?route=moderation_notice', {}, true); } catch (e) { return; }
  if (!d || !d.active) return;

  // 同一个暂停事件同一会话只弹一次，避免每次刷新概览都糊一脸。
  const key = 'apigw-ban-notice:' + (d.created_at || '');
  try { if (sessionStorage.getItem(key)) return; sessionStorage.setItem(key, '1'); } catch (e) {}

  const T = App.esc;
  const tk = d.latest_ticket;
  const STATUS = { open: '待处理', processing: '处理中', closed: '已关闭' };
  const ticketLine = tk
    ? '你已提交工单 #' + (+tk.id) + '「' + T(tk.subject) + '」，当前状态：' + T(STATUS[tk.status] || tk.status || '—') + '。'
    : '目前还没有提交过申诉工单。';

  App.modal(`
    <div class="modal" style="max-width:620px;">
      <button class="modal-close" data-close>×</button>
      <h3>API 权限已暂停</h3>
      <p class="modal-sub">${T(d.reason || '疑似违反平台规定')}（${T(d.created_at || '')}）</p>
      <div style="white-space:pre-wrap;line-height:1.8;font-size:var(--fs-1,11px);">
        系统检测到一次疑似违反平台规定的内容，已暂停本账号的 API 调用与新建密钥。
        <b>登录、查看数据、工单等功能不受影响。</b>
        ${d.detail ? '<br><span style="opacity:.7;">命中：' + T(d.detail) + '</span>' : ''}
        <br><br>${ticketLine}
        <br>如认为这是误判，请在「工单」里提交申诉；管理员会直接查看对应的原始请求并核实。
      </div>
      <div class="modal-actions">
        <button class="btn ghost" data-close>知道了</button>
        <a class="btn primary" href="/user/tickets.html">去提交工单</a>
      </div>
    </div>`);
})();
